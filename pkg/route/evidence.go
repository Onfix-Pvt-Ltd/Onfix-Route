package route

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Observation is the independently graded result for one assigned task and
// deployment. A nil cost means the charge is unresolved, even for a failure.
type Observation struct {
	Task    string   `json:"task"`
	Family  string   `json:"family"`
	ID      string   `json:"id"`
	Correct bool     `json:"correct"`
	OnTime  bool     `json:"on_time"`
	CostUSD *float64 `json:"cost_usd"`
	FirstMS float64  `json:"first_ms"`
	TotalMS float64  `json:"total_ms"`
	Failure string   `json:"failure"`
	// Optional development-only evidence. Group is an ordinal within one run.
	Checked *bool     `json:"checker_accepted,omitempty"`
	Group   int       `json:"group_index,omitempty"`
	Shape   *[6]uint8 `json:"shape,omitempty"`
}

type Evidence struct {
	Family        string   `json:"family"`
	ID            string   `json:"id"`
	Tasks         int      `json:"tasks"`
	Correct       int      `json:"correct"`
	OnTime        int      `json:"on_time"`
	Successful    int      `json:"successful"`
	Unknown       int      `json:"unknown"`
	TotalUSD      *float64 `json:"total_usd"`
	PerSuccessUSD *float64 `json:"per_success_usd"`
	QualityLower  float64  `json:"quality_lower"`
	TimelyLower   float64  `json:"timely_lower"`
	P95FirstMS    float64  `json:"p95_first_ms"`
	P95TotalMS    float64  `json:"p95_total_ms"`
	Both          int      `json:"both"`
	OnlyCandidate int      `json:"only_candidate"`
	OnlyReference int      `json:"only_reference"`
	Neither       int      `json:"neither"`
	LossUpper     float64  `json:"loss_upper"`
	Savings       *float64 `json:"savings"`
	BreakEven     *int     `json:"break_even"`
	Eligible      bool     `json:"eligible"`
	Reason        string   `json:"reason"`
}

// Lower returns the one-sided 95% exact binomial (Clopper-Pearson) lower
// bound, with zero for an empty or invalid experiment.
func Lower(passes, n int) float64 {
	return lower(passes, n, .05)
}

func lower(passes, n int, alpha float64) float64 {
	if n <= 0 || passes <= 0 || passes > n {
		return 0
	}
	if passes == n {
		return math.Exp(math.Log(alpha) / float64(n))
	}
	// Invert the binomial upper tail in log space. This avoids underflow
	// and avoids subtracting a probability near one from one.
	logN, _ := math.Lgamma(float64(n) + 1)
	logK, _ := math.Lgamma(float64(passes) + 1)
	logRest, _ := math.Lgamma(float64(n-passes) + 1)
	logChoose := logN - logK - logRest
	wanted := math.Log(alpha)
	lo, hi := 0.0, 1.0
	for range 60 {
		p := (lo + hi) / 2
		logOdds := math.Log(p) - math.Log1p(-p)
		term := logChoose + float64(passes)*math.Log(p) + float64(n-passes)*math.Log1p(-p)
		tail := term
		for k := passes; k < n; k++ {
			term += math.Log(float64(n-k)) - math.Log(float64(k+1)) + logOdds
			if term > tail {
				tail = term + math.Log1p(math.Exp(tail-term))
			} else {
				tail += math.Log1p(math.Exp(term - tail))
			}
		}
		if tail < wanted {
			lo = p
		} else {
			hi = p
		}
	}
	return lo
}

type taskRows map[string][]Observation

func matchedTasks(a, b taskRows) []string {
	all := make([]string, 0, len(a)+len(b))
	for task := range a {
		all = append(all, task)
	}
	for task := range b {
		if _, exists := a[task]; !exists {
			all = append(all, task)
		}
	}
	sort.Strings(all)
	return all
}

func finiteNonnegative(v float64) bool {
	return v >= 0 && !math.IsInf(v, 0)
}

func grade(rows []Observation) (correct, timely bool) {
	if len(rows) != 1 || strings.TrimSpace(rows[0].Task) == "" || strings.TrimSpace(rows[0].ID) == "" || strings.TrimSpace(rows[0].Family) == "" {
		return false, false
	}
	r := rows[0]
	correct, timely = r.Correct, r.OnTime
	// A wrong answer can finish on time and a correct answer can arrive
	// late. Other failures represent an unfinished or invalid task.
	switch r.Failure {
	case "incorrect":
		correct = false
	case "deadline":
		timely = false
	case "":
	default:
		return false, false
	}
	if r.FirstMS == 0 || !finiteNonnegative(r.FirstMS) || !finiteNonnegative(r.TotalMS) || r.TotalMS < r.FirstMS {
		timely = false
	}
	return correct, timely
}

func p95(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	return values[int(math.Ceil(.95*float64(len(values))))-1]
}

func summarizeEvidence(family, id string, rows taskRows, tasks []string, alpha float64) (Evidence, bool) {
	e := Evidence{Family: family, ID: id, Tasks: len(tasks)}
	valid := strings.TrimSpace(id) != "" && strings.TrimSpace(family) != "" && len(tasks) > 0
	var costs, first, total []float64
	for _, task := range tasks {
		observed := rows[task]
		if len(observed) != 1 || strings.TrimSpace(task) == "" {
			valid = false
		}
		if len(observed) == 0 {
			e.Unknown++
		}
		for _, row := range observed {
			if row.CostUSD == nil || !finiteNonnegative(*row.CostUSD) {
				e.Unknown++
			} else {
				costs = append(costs, *row.CostUSD)
			}
			if finiteNonnegative(row.FirstMS) && finiteNonnegative(row.TotalMS) && row.TotalMS >= row.FirstMS {
				if row.FirstMS > 0 {
					first = append(first, row.FirstMS)
				}
				if row.TotalMS > 0 {
					total = append(total, row.TotalMS)
				}
			} else {
				valid = false
			}
		}
		correct, timely := grade(observed)
		if correct {
			e.Correct++
		}
		if timely {
			e.OnTime++
		}
		if correct && timely {
			e.Successful++
		}
	}
	e.QualityLower = lower(e.Correct, len(tasks), alpha)
	e.TimelyLower = lower(e.OnTime, len(tasks), alpha)
	e.P95FirstMS, e.P95TotalMS = p95(first), p95(total)
	if e.Unknown == 0 && e.Tasks > 0 {
		// Stable summation order, even for malformed or duplicated rows.
		sort.Float64s(costs)
		var sum, compensation float64
		for _, cost := range costs {
			adjusted := cost - compensation
			next := sum + adjusted
			compensation = (next - sum) - adjusted
			sum = next
		}
		if finiteNonnegative(sum) {
			e.TotalUSD = &sum
			if e.Successful > 0 {
				average := sum / float64(e.Successful)
				e.PerSuccessUSD = &average
			}
		} else {
			e.Unknown++
		}
	}
	return e, valid
}

func compareEvidence(candidate *Evidence, reference Evidence, a, b taskRows, tasks []string, alpha float64) {
	lost := 0
	for _, task := range tasks {
		correctA, timelyA := grade(a[task])
		correctB, timelyB := grade(b[task])
		successA, successB := correctA && timelyA, correctB && timelyB
		switch {
		case successA && successB:
			candidate.Both++
		case successA:
			candidate.OnlyCandidate++
		case successB:
			candidate.OnlyReference++
		default:
			candidate.Neither++
		}
		if correctB && !correctA {
			lost++
		}
	}
	// Bounding the probability of reference-only correct tasks also bounds
	// the net paired correctness loss, without optimistic use of candidate
	// gains to cancel misses on the reference's successful tasks.
	candidate.LossUpper = 1 - lower(len(tasks)-lost, len(tasks), alpha)
	if candidate.PerSuccessUSD != nil && reference.PerSuccessUSD != nil && *reference.PerSuccessUSD > 0 {
		savings := 1 - *candidate.PerSuccessUSD / *reference.PerSuccessUSD
		if !math.IsInf(savings, 0) && !math.IsNaN(savings) {
			candidate.Savings = &savings
		}
	}
}

// Evaluate compares each deployment with the fixed reference on matched tasks
// in the same family. Only a precommitted invoice holdout with one alternative
// can qualify for automatic use. Callers must verify dataset independence,
// grades, authorization and deployment identity before supplying observations.
func Evaluate(rows []Observation, reference string, holdout bool, evaluationCost *float64) []Evidence {
	families := map[string]map[string]taskRows{}
	models := map[string]bool{}
	for _, row := range rows {
		models[row.ID] = true
		if families[row.Family] == nil {
			families[row.Family] = map[string]taskRows{}
		}
		byID := families[row.Family]
		if byID[row.ID] == nil {
			byID[row.ID] = taskRows{}
		}
		byID[row.ID][row.Task] = append(byID[row.ID][row.Task], row)
	}
	alpha := .05
	if holdout {
		// Five simultaneous tests: absolute correctness and timely completion
		// for both arms, and the upper bound on paired correctness loss.
		alpha /= 5
	}
	var result []Evidence
	familyNames := make([]string, 0, len(families))
	for family := range families {
		familyNames = append(familyNames, family)
	}
	sort.Strings(familyNames)
	for _, family := range familyNames {
		byID := families[family]
		refRows := byID[reference]
		if refRows != nil {
			e, _ := summarizeEvidence(family, reference, refRows, matchedTasks(refRows, nil), alpha)
			e.Reason = "Fixed reference for this workload."
			result = append(result, e)
		}
		ids := make([]string, 0, len(byID))
		for id := range byID {
			if id != reference {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		for _, id := range ids {
			candidateRows := byID[id]
			tasks := matchedTasks(candidateRows, refRows)
			e, valid := summarizeEvidence(family, id, candidateRows, tasks, alpha)
			ref, refValid := summarizeEvidence(family, reference, refRows, tasks, alpha)
			compareEvidence(&e, ref, candidateRows, refRows, tasks, alpha)
			if e.Savings != nil && *e.Savings > 0 && evaluationCost != nil && finiteNonnegative(*evaluationCost) {
				count := math.Ceil(*evaluationCost / (*ref.PerSuccessUSD - *e.PerSuccessUSD))
				if count >= 0 && count < float64(math.MaxInt) {
					n := int(count)
					e.BreakEven = &n
				}
			}
			switch {
			case refRows == nil:
				e.Reason = "No fixed reference observations for this workload."
			case !valid || !refValid:
				e.Reason = "Incomplete or invalid matched observations. Each assigned task requires exactly one valid result per model."
			case e.PerSuccessUSD == nil || ref.PerSuccessUSD == nil:
				e.Reason = "Cost per success unavailable. Resolve missing charges and ensure both models have successful tasks."
			case !holdout:
				e.Reason = fmt.Sprintf("Development evidence (%d tasks). A fresh precommitted holdout is required.", e.Tasks)
			case family != "invoice":
				e.Reason = "Automatic eligibility is limited to the invoice workload."
			case len(models) != 2 || len(byID) != 2:
				e.Reason = "Confirmatory holdout requires exactly one reference and one precommitted alternative."
			case e.QualityLower < .95 || ref.QualityLower < .95:
				e.Reason = fmt.Sprintf("Insufficient correctness evidence (%d tasks). Both adjusted lower bounds must reach 95%% (candidate %.2f%%, reference %.2f%%).", e.Tasks, 100*e.QualityLower, 100*ref.QualityLower)
			case e.TimelyLower < .95 || ref.TimelyLower < .95:
				e.Reason = fmt.Sprintf("Insufficient deadline evidence (%d tasks). Both adjusted lower bounds for meeting both deadlines must reach 95%% (candidate %.2f%%, reference %.2f%%).", e.Tasks, 100*e.TimelyLower, 100*ref.TimelyLower)
			case e.LossUpper > .01:
				e.Reason = fmt.Sprintf("Insufficient paired accuracy evidence (%d tasks). The adjusted upper bound on loss is %.2f%%. The limit is 1%%.", e.Tasks, 100*e.LossUpper)
			case e.Savings == nil || *e.Savings <= 0:
				e.Reason = "No measured reduction in cost per successful task versus the reference."
			default:
				e.Eligible = true
				e.Reason = "Meets the matched holdout quality, timing, paired loss and cost requirements."
			}
			result = append(result, e)
		}
	}
	return result
}

// Cohort yields a stable, nested rollout cohort for a profile and session.
// An unidentified session is never placed into an automatic rollout.
func Cohort(profile, session string, percent int) bool {
	if strings.TrimSpace(profile) == "" || strings.TrimSpace(session) == "" || percent <= 0 || percent > 100 {
		return false
	}
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(profile)))
	h := sha256.New()
	h.Write(size[:])
	h.Write([]byte(profile))
	h.Write([]byte(session))
	return binary.BigEndian.Uint64(h.Sum(nil)[:8])%100 < uint64(percent)
}
