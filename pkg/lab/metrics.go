package lab

import (
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
)

func (c *Calibration) observe(p float64, success bool) {
	if c.Brier == nil {
		c.Brier = num(0)
		for i := range 10 {
			c.Bins = append(c.Bins, Bin{Lower: float64(i) / 10, Upper: float64(i+1) / 10})
		}
	}
	expected := 0.0
	if success {
		expected = 1
	} else if p >= floor {
		c.ConfidentErrors++
	}
	c.Predictions++
	*c.Brier += ((p-expected)*(p-expected) - *c.Brier) / float64(c.Predictions)
	b := &c.Bins[min(9, int(p*10))]
	b.Count++
	b.Predicted += (p - b.Predicted) / float64(b.Count)
	b.Observed += (expected - b.Observed) / float64(b.Count)
}

func p95(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sort.Float64s(values)
	return num(values[(95*len(values)+99)/100-1])
}

func (p *Policy) summarize() {
	p.Tasks = len(p.Rows)
	p.Chosen = map[string]int{}
	p.TotalUSD = num(0)
	var first, total []float64
	for _, v := range p.Rows {
		p.TotalUSD = add(p.TotalUSD, v.CostUSD)
		p.Chosen[v.Model]++
		if v.Correct {
			p.Correct++
		}
		if v.Success {
			p.Successful++
		}
		if v.OnTime {
			p.OnTime++
		}
		if v.Abstained {
			p.Abstentions++
		}
		if v.Changed {
			p.Changed++
		}
		if v.Checked {
			p.Checks++
		}
		if v.Escalated {
			p.Escalations++
		}
		if v.FalseAccept {
			p.FalseAccepts++
		}
		if v.FirstMS > 0 {
			first = append(first, v.FirstMS)
		}
		total = append(total, v.TotalMS)
	}
	p.Attempts = p.Tasks + p.Escalations
	p.P95FirstMS, p.P95TotalMS = p95(first), p95(total)
	if p.Successful > 0 && p.TotalUSD != nil {
		p.PerSuccessUSD = num(*p.TotalUSD / float64(p.Successful))
	}
}

type pair struct {
	cost, baseline float64
	wins, refWins  int
}

// Paired percentile interval conditional on the frozen out-of-fold choices.
// The same group draws are used for every strategy. This is descriptive,
// with no claim of simultaneous coverage after trying multiple scenarios.
func interval(rows []Case, ref, p *Policy) (*float64, *float64) {
	index := map[string]int{}
	var groups []pair
	for i, c := range rows {
		j, ok := index[c.Group]
		if !ok {
			j = len(groups)
			index[c.Group] = j
			groups = append(groups, pair{})
		}
		g := &groups[j]
		g.cost += *p.Rows[i].CostUSD
		g.baseline += *ref.Rows[i].CostUSD
		if p.Rows[i].Success {
			g.wins++
		}
		if ref.Rows[i].Success {
			g.refWins++
		}
	}
	if len(groups) < 10 {
		return nil, nil
	}
	rng := rand.New(rand.NewPCG(817, 91))
	estimates := make([]float64, 0, 400)
	for range 400 {
		var sample pair
		for range groups {
			g := groups[rng.IntN(len(groups))]
			sample.cost += g.cost
			sample.baseline += g.baseline
			sample.wins += g.wins
			sample.refWins += g.refWins
		}
		if sample.wins > 0 && sample.refWins > 0 && sample.baseline > 0 {
			savings := 1 - (sample.cost/float64(sample.wins))/(sample.baseline/float64(sample.refWins))
			if !math.IsInf(savings, 0) {
				estimates = append(estimates, savings)
			}
		}
	}
	if len(estimates) < 380 {
		return nil, nil
	}
	sort.Float64s(estimates)
	return num(estimates[len(estimates)/40]), num(estimates[len(estimates)-1-len(estimates)/40])
}

func (r *Report) summarize(data []Case, ids []string) {
	r.AvoidableUSD = num(0)
	for _, c := range data {
		ref := c.Results[ids[0]]
		cheapest := math.Inf(1)
		possible := false
		for _, id := range ids {
			o := c.Results[id]
			if o.USD == nil {
				r.AvoidableUSD = nil
			}
			if o.Correct && timely(o, r.Scenario, 0) {
				possible = true
				if o.USD != nil {
					cheapest = min(cheapest, *o.USD)
				}
			}
		}
		if possible {
			r.PossibleSuccesses++
		}
		if r.AvoidableUSD != nil && ref.Correct && timely(ref, r.Scenario, 0) {
			*r.AvoidableUSD += *ref.USD - cheapest
		}
	}
	ref := &r.Policies[reference]
	for i := range r.Policies {
		p := &r.Policies[i]
		p.summarize()
		if ref.PerSuccessUSD == nil || *ref.PerSuccessUSD <= 0 || p.PerSuccessUSD == nil {
			continue
		}
		saving := 1 - *p.PerSuccessUSD / *ref.PerSuccessUSD
		if !math.IsInf(saving, 0) {
			p.Savings = num(saving)
			if i != reference {
				p.Low, p.High = interval(data, ref, p)
			}
		}
	}
	r.Advice = r.recommend(data)
}

// Require each measured workload to meet the exploratory floors. An aggregate
// saving alone is insufficient even to recommend a follow-up experiment.
func passes(p, ref Policy) bool {
	slices := map[string]*stats{}
	for i, v := range p.Rows {
		if slices[v.Family] == nil {
			slices[v.Family] = &stats{}
		}
		a := slices[v.Family]
		a.tasks++
		if v.Correct {
			a.correct++
		} else if ref.Rows[i].Correct {
			a.losses++
		}
		if v.OnTime {
			a.timely++
		}
	}
	for _, a := range slices {
		if a.correct*100 < a.tasks*95 || a.timely*100 < a.tasks*95 || a.losses*100 > a.tasks {
			return false
		}
	}
	return true
}

func (r Report) recommend(data []Case) string {
	prefix := ""
	if r.Source.Illustrative {
		prefix = "Simulation only. "
	}
	return prefix + r.finding(data)
}

func (r Report) finding(data []Case) string {
	ref := r.Policies[reference]
	if r.EvaluationUSD == nil {
		return "Some charges are unknown. Resolve missing usage before comparing costs."
	}
	if ref.PerSuccessUSD == nil {
		return "No reference successes at these deadlines. Check the reference and timing limits."
	}
	if *ref.PerSuccessUSD == 0 {
		return "The reference has no recorded cost. Include local compute costs to compare savings."
	}
	if r.Groups < 10 {
		return "Too few independent groups to estimate savings reliably. Collect more development cases."
	}
	if !passes(ref, ref) {
		return "The reference missed a workload floor. Review its errors and latency before expanding the experiment."
	}

	// A screening result can propose a fresh test only. Prefer simpler policies
	// when cost intervals overlap or the gain is too small to justify complexity.
	best := reference
	for _, i := range []int{fixed, rules, learner, escalation} {
		p := &r.Policies[i]
		if p.PerSuccessUSD == nil || p.Changed == 0 || p.FalseAccepts != 0 || !passes(*p, ref) || p.Low == nil || *p.Low <= 0 || p.Savings == nil || *p.Savings < .20 {
			continue
		}
		if i == learner {
			control := r.Policies[shuffle]
			if control.PerSuccessUSD != nil && *p.PerSuccessUSD >= *control.PerSuccessUSD {
				continue
			}
		}
		if best != reference {
			simpler := &r.Policies[best]
			if *simpler.PerSuccessUSD <= 0 || *p.PerSuccessUSD > .9*(*simpler.PerSuccessUSD) || !passes(*p, *simpler) {
				continue
			}
			low, _ := interval(data, simpler, p)
			if low == nil || *low <= 0 {
				continue
			}
		}
		best = i
	}
	p := r.Policies[best]
	if best == reference {
		return "Keep the reference. No alternative cleared the 20% savings target and all workload and uncertainty checks."
	}
	finding := fmt.Sprintf("%s reduced cost per success by %.1f%% against the reference on these tasks.", p.Label, 100*(*p.Savings))
	if r.Source.Illustrative {
		return finding + " Replay a development run to test your own models."
	}
	return finding + " Test this result on fresh independent groups. Live routing is unchanged."
}
