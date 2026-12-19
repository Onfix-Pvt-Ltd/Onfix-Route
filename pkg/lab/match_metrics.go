package lab

import (
	"math"
	"math/big"
	"math/rand/v2"
	"sort"
	"strconv"
)

func matchTotals(arms []MatchArm) MatchSide {
	side := MatchSide{TotalUSD: num(0)}
	var first, total []float64
	for _, arm := range arms {
		if arm.Correct {
			side.Correct++
		}
		if arm.OnTime {
			side.OnTime++
		}
		if arm.Success {
			side.Successful++
		}
		if arm.Model != "" {
			side.ModelCalls++
		}
		if arm.Escalated {
			side.ModelCalls++
		}
		side.ExtraCalls += arm.ExtraCalls
		side.DecisionMS += arm.DecisionMS
		side.DecisionUSD += arm.DecisionUSD
		side.TotalUSD = add(side.TotalUSD, arm.CostUSD)
		if arm.FirstMS > 0 {
			first = append(first, arm.FirstMS)
		}
		total = append(total, arm.TotalMS)
	}
	side.P95FirstMS, side.P95TotalMS = p95(first), p95(total)
	if side.TotalUSD != nil && side.Successful > 0 {
		side.PerSuccessUSD = num(*side.TotalUSD / float64(side.Successful))
	}
	return side
}

type matchGroup struct {
	tasks, correctDelta               int
	candidateSuccess, baselineSuccess int
	candidateCost, baselineCost       float64
}

func matchMetrics(family string, pairs []MatchPair) MatchMetrics {
	m := MatchMetrics{Family: family, Tasks: len(pairs)}
	candidate := make([]MatchArm, 0, len(pairs))
	baseline := make([]MatchArm, 0, len(pairs))
	groups := make(map[string]*matchGroup)
	for _, p := range pairs {
		c, b := p.Candidate, p.Baseline
		candidate = append(candidate, c)
		baseline = append(baseline, b)
		switch {
		case c.Success && b.Success:
			m.Both++
		case c.Success:
			m.CandidateOnly++
		case b.Success:
			m.BaselineOnly++
		default:
			m.Neither++
		}
		if c.Model != b.Model {
			m.Changed++
		}
		g := groups[p.Group]
		if g == nil {
			g = &matchGroup{}
			groups[p.Group] = g
		}
		g.tasks++
		if c.Correct {
			g.correctDelta++
		}
		if b.Correct {
			g.correctDelta--
		}
		if c.Success {
			g.candidateSuccess++
		}
		if b.Success {
			g.baselineSuccess++
		}
		if c.CostUSD != nil {
			g.candidateCost += *c.CostUSD
		}
		if b.CostUSD != nil {
			g.baselineCost += *b.CostUSD
		}
	}
	m.Candidate, m.Baseline = matchTotals(candidate), matchTotals(baseline)
	m.Groups = len(groups)
	if m.Tasks > 0 {
		m.AccuracyDelta = float64(m.Candidate.Correct-m.Baseline.Correct) / float64(m.Tasks)
	}
	if m.Candidate.TotalUSD != nil && m.Baseline.TotalUSD != nil {
		m.Savings = relativeSavings(*m.Candidate.TotalUSD, *m.Baseline.TotalUSD, m.Candidate.Successful, m.Baseline.Successful)
	}
	if m.Groups >= 10 {
		matchIntervals(&m, groups)
	}
	return m
}

func relativeSavings(candidateCost, baselineCost float64, candidateSuccess, baselineSuccess int) *float64 {
	if candidateSuccess == 0 || baselineSuccess == 0 || baselineCost <= 0 {
		return nil
	}
	// Scale the costs before taking their ratio, preserving very small costs
	// even when dividing by a success count would underflow.
	c, ce := math.Frexp(candidateCost)
	b, be := math.Frexp(baselineCost)
	ratio := math.Ldexp(c/b*float64(baselineSuccess)/float64(candidateSuccess), ce-be)
	saving := 1 - ratio
	if math.IsInf(saving, 0) || math.IsNaN(saving) {
		return nil
	}
	return num(saving)
}

// Descriptive paired percentile ranges, conditional on the frozen decisions.
// Every draw samples complete groups with replacement. The same draw supplies
// both estimates, and the estimates keep their original per-task denominators.
func matchIntervals(m *MatchMetrics, groups map[string]*matchGroup) {
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sorted := make([]matchGroup, len(keys))
	for i, key := range keys {
		sorted[i] = *groups[key]
	}
	rng := rand.New(rand.NewPCG(817, 91))
	accuracy := make([]float64, 0, 1000)
	savings := make([]float64, 0, 1000)
	for range 1000 {
		var sample matchGroup
		for range sorted {
			g := &sorted[rng.IntN(len(sorted))]
			sample.tasks += g.tasks
			sample.correctDelta += g.correctDelta
			sample.candidateSuccess += g.candidateSuccess
			sample.baselineSuccess += g.baselineSuccess
			sample.candidateCost += g.candidateCost
			sample.baselineCost += g.baselineCost
		}
		accuracy = append(accuracy, float64(sample.correctDelta)/float64(sample.tasks))
		if m.Savings != nil {
			if s := relativeSavings(sample.candidateCost, sample.baselineCost, sample.candidateSuccess, sample.baselineSuccess); s != nil {
				savings = append(savings, *s)
			}
		}
	}
	m.AccuracyLow, m.AccuracyHigh = matchPercentiles(accuracy)
	m.SavingsLow, m.SavingsHigh = matchPercentiles(savings)
}

func matchPercentiles(values []float64) (*float64, *float64) {
	if len(values) < 950 {
		return nil, nil
	}
	sort.Float64s(values)
	return num(values[len(values)/40]), num(values[len(values)-1-len(values)/40])
}

// Both arms replay the same task order: a PCG(411, 71) shuffle of the sorted
// task IDs. An arm stops at the first ticket it cannot afford; unknown charges
// anywhere in the cohort make the comparison unavailable.
func matchBudget(pairs []MatchPair, limit float64) *MatchBudget {
	cap := decimalUSD(limit)
	if cap == nil {
		return nil
	}
	order := make([]int, len(pairs))
	for i, p := range pairs {
		if p.Candidate.CostUSD == nil || p.Baseline.CostUSD == nil ||
			!bounded(*p.Candidate.CostUSD, math.MaxFloat64) || !bounded(*p.Baseline.CostUSD, math.MaxFloat64) {
			return nil
		}
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return pairs[order[i]].Task < pairs[order[j]].Task })
	rand.New(rand.NewPCG(411, 71)).Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	candidate := make([]MatchArm, 0, len(pairs))
	baseline := make([]MatchArm, 0, len(pairs))
	for _, i := range order {
		candidate = append(candidate, pairs[i].Candidate)
		baseline = append(baseline, pairs[i].Baseline)
	}
	return &MatchBudget{LimitUSD: limit, Candidate: matchSpend(candidate, cap), Baseline: matchSpend(baseline, cap)}
}

// Interpret the displayed inputs as decimal amounts using the shortest
// round-trip representation. This avoids binary addition artifacts (e.g.
// $0.10 + $0.20 at a $0.30 cap) without rounding away sub-cent charges.
func decimalUSD(amount float64) *big.Rat {
	if amount < 0 || math.IsInf(amount, 0) || math.IsNaN(amount) {
		return nil
	}
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(amount, 'g', -1, 64))
	return r
}

func matchSpend(arms []MatchArm, cap *big.Rat) MatchSpend {
	var s MatchSpend
	spent := new(big.Rat)
	for _, arm := range arms {
		charge := decimalUSD(*arm.CostUSD)
		next := new(big.Rat).Add(spent, charge)
		if next.Cmp(cap) > 0 {
			break
		}
		spent = next
		s.Attempted++
		if arm.Correct {
			s.Correct++
		}
		if arm.Success {
			s.Successful++
		}
	}
	s.SpentUSD, _ = spent.Float64()
	return s
}
