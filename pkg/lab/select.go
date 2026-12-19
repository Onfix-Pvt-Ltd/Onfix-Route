package lab

import (
	"fmt"
	"math"
)

const floor = .95

type stats struct {
	tasks, correct, timely, successes, losses int
	cost                                      float64
	unknown                                   bool
	groups                                    map[string]bool
}

func timely(o Outcome, s Scenario, delay float64) bool {
	return o.Complete && o.FirstMS > 0 && o.FirstMS+delay <= float64(s.FirstMS) && o.TotalMS+delay <= float64(s.TotalMS)
}
func (v *stats) observe(c Case, id, ref string, s Scenario, delay float64) {
	o := c.Results[id]
	if v.groups == nil {
		v.groups = map[string]bool{}
	}
	v.groups[c.Group] = true
	v.tasks++
	if o.Correct {
		v.correct++
	} else if c.Results[ref].Correct {
		v.losses++
	}
	if timely(o, s, delay) {
		v.timely++
		if o.Correct {
			v.successes++
		}
	}
	if o.USD == nil {
		v.unknown = true
	} else {
		v.cost += *o.USD + s.ExtraUSD
	}
}
func (v stats) price() float64 {
	if v.unknown || v.tasks == 0 {
		return math.Inf(1)
	}
	return v.cost / float64(v.tasks)
}

type arm struct {
	id     string
	global stats
	family map[string]*stats
	fit    *Predictor
}

func train(rows []Case, models []string, s Scenario) []arm {
	return trainArms(rows, models, s, true)
}

func trainArms(rows []Case, models []string, s Scenario, fit bool) []arm {
	arms := make([]arm, len(models))
	for i, id := range models {
		a := arm{id: id, family: map[string]*stats{}}
		var samples []Sample
		for _, c := range rows {
			a.global.observe(c, id, models[0], s, 0)
			if a.family[c.Family] == nil {
				a.family[c.Family] = &stats{}
			}
			a.family[c.Family].observe(c, id, models[0], s, s.RouterMS)
			o := c.Results[id]
			if fit {
				samples = append(samples, Sample{Group: c.Group, Family: c.Family, X: c.X, Success: o.Correct && timely(o, s, s.RouterMS)})
			}
		}
		if fit {
			a.fit = Fit(samples)
		}
		arms[i] = a
	}
	return arms
}

// Only pre-dispatch inputs cross the selection boundary. The outer test
// matrix is unavailable to all three selectors and to the shuffle control.
type query struct {
	family string
	x      [6]float64
	check  bool
}
type choice struct {
	id, reason  string
	probability *float64
	abstain     bool
}

func fallback(ref, reason string) choice { return choice{id: ref, reason: reason, abstain: true} }

func measured(arms []arm, family string, router float64) choice {
	ref := arms[0].id
	best := fallback(ref, "No cheaper option met the observed training floors.")
	score := math.Inf(1)
	for i, a := range arms {
		v := &a.global
		if family != "" {
			v = a.family[family]
		}
		if v == nil || len(v.groups) < 4 {
			return fallback(ref, "Fewer than four training groups. Kept the reference.")
		}
		if i == 0 && v.unknown {
			return fallback(ref, "The reference price is unresolved.")
		}
		if i > 0 && (v.correct*100 < v.tasks*95 || v.timely*100 < v.tasks*95 || v.losses*100 > v.tasks) {
			continue
		}
		if v.successes == 0 || v.unknown {
			continue
		}
		perSuccess := (v.cost + float64(v.tasks)*router) / float64(v.successes)
		if perSuccess < score {
			score = perSuccess
			if i > 0 {
				best = choice{id: a.id, reason: fmt.Sprintf("Lowest training cost per success across %d groups. Passed correctness, timing and paired loss checks.", len(v.groups))}
			}
		}
	}
	return best
}

func learned(arms []arm, q query, s Scenario) (choice, map[string]float64) {
	ref := arms[0].id
	best := fallback(ref, "No lower-cost prediction cleared 95% success.")
	scores := map[string]float64{}
	minimum := math.Inf(1)
	for i, a := range arms {
		v := a.family[q.family]
		p, ok := a.fit.Predict(q.family, q.x)
		if !ok || v == nil {
			continue
		}
		scores[a.id] = p
		if i == 0 {
			best.probability = num(p)
			if !v.unknown {
				minimum = (v.price() + s.RouterUSD) / p
			}
			continue
		}
		if p < floor || v.unknown || math.IsInf(minimum, 1) {
			continue
		}
		cost := (v.price() + s.RouterUSD) / p
		if cost < minimum {
			minimum = cost
			best = choice{id: a.id, reason: "Lowest estimated cost per success above the 95% prediction floor.", probability: num(p)}
		}
	}
	if len(scores) == 0 {
		best.reason = "Too few independent training groups to predict this workload."
	}
	if v := arms[0].family[q.family]; v != nil && v.unknown {
		best.reason = "The reference price is unresolved."
	}
	return best, scores
}

func buffered(arms []arm, q query, s Scenario) choice {
	ref := arms[0].id
	if !q.check || q.family != "invoice" {
		return fallback(ref, "No independent document check is available.")
	}
	v := arms[0].family[q.family]
	if v == nil || len(v.groups) < 4 || v.unknown {
		return fallback(ref, "Too few groups or an unresolved reference price.")
	}
	best := fallback(ref, "No cheaper first attempt after the check fee.")
	minimum := v.price()
	for _, a := range arms[1:] {
		cost := a.family[q.family].price() + s.CheckUSD
		if cost < minimum {
			minimum = cost
			best = choice{id: a.id, reason: "Buffered the cheaper answer for a document check."}
		}
	}
	return best
}
