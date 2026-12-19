package lab

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
)

func num(x float64) *float64 { return &x }
func add(a, b *float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	return num(*a + *b)
}
func bounded(x, limit float64) bool { return x >= 0 && x <= limit }

var badMatrix = errors.New("Use a complete paired development comparison with one result per task and model.")

func prepare(src Source, s *Scenario, data []Case) (models []string, rows []Case, cost *float64, err error) {
	if src.ID == "" || s.ID != src.ID || src.Blocked != "" || !slices.Contains([]string{"sample", "demo", "screen", "pilot", "study"}, src.Suite) {
		return nil, nil, nil, errors.New("Choose a completed development comparison. Qualification data is sealed.")
	}
	if s.FirstMS == 0 {
		s.FirstMS = src.FirstMS
	}
	if s.TotalMS == 0 {
		s.TotalMS = src.TotalMS
	}
	if s.FirstMS < 1 || s.TotalMS < s.FirstMS || s.TotalMS > 120000 || s.Volume < 0 || s.Volume > 1e9 || !bounded(s.CheckMS, 120000) || !bounded(s.RouterMS, 120000) || !bounded(s.CheckUSD, 1e6) || !bounded(s.RouterUSD, 1e6) || !bounded(s.ExtraUSD, 1e6) {
		return nil, nil, nil, errors.New("Use ordered deadlines and delays up to 120,000 ms, costs up to $1,000,000 and volume up to one billion. Negative values are invalid.")
	}
	if len(data) != src.Tasks || len(data) < 2 || len(data) > 1200 || len(src.Models) < 2 || len(src.Models) > 4 {
		return nil, nil, nil, badMatrix
	}
	if s.Omit == nil {
		s.Omit = []string{}
	}
	all := map[string]bool{}
	for i, m := range src.Models {
		if m.ID == "" || all[m.ID] {
			return nil, nil, nil, badMatrix
		}
		all[m.ID] = true
		if i == 0 || !slices.Contains(s.Omit, m.ID) {
			models = append(models, m.ID)
		}
	}
	if len(models) < 2 || len(models)+len(s.Omit) != len(all) {
		return nil, nil, nil, errors.New("Keep the reference and at least one challenger. Only distinct challengers can be omitted.")
	}
	seen := map[string]bool{}
	cost = num(0)
	// Canonicalize before summing the evaluation bill, including omitted arms
	// and filtered families. Floating-point addition is order dependent.
	data = slices.Clone(data)
	sort.Slice(data, func(i, j int) bool { return data[i].Task < data[j].Task })
	for _, c := range data {
		if c.Task == "" || c.Group == "" || seen[c.Task] || !slices.Contains([]string{"invoice", "code", "question", "challenge"}, c.Family) || !validFitFeatures(c.X) || len(c.Results) != len(all) || c.Checks && c.Family != "invoice" {
			return nil, nil, nil, badMatrix
		}
		seen[c.Task] = true
		for _, m := range src.Models {
			o, ok := c.Results[m.ID]
			if !ok || !bounded(o.FirstMS, o.TotalMS) || !bounded(o.TotalMS, 1e10) || o.USD != nil && !bounded(*o.USD, 1e9) || (o.Accepted || o.Correct) && !o.Complete || o.Accepted && !c.Checks {
				return nil, nil, nil, badMatrix
			}
			cost = add(cost, o.USD)
		}
		if s.Family == "" || c.Family == s.Family {
			rows = append(rows, c)
		}
	}
	if len(rows) == 0 {
		return nil, nil, nil, errors.New("Choose a workload in this comparison.")
	}
	return models, rows, cost, nil
}

func split(data []Case) (map[string]int, int) {
	var groups []string
	folds := map[string]int{}
	for _, c := range data {
		if _, ok := folds[c.Group]; !ok {
			groups = append(groups, c.Group)
			folds[c.Group] = 0
		}
	}
	sort.Strings(groups)
	rand.New(rand.NewPCG(37, 61)).Shuffle(len(groups), func(i, j int) { groups[i], groups[j] = groups[j], groups[i] })
	k := min(len(groups), 5)
	for i, g := range groups {
		folds[g] = 1 + i%k
	}
	return folds, k
}

const (
	reference = iota
	fixed
	rules
	learner
	shuffle
	escalation
)

// Replay performs grouped cross-fitting. All model decisions are frozen for
// each fold before looking up outcomes. No policy survives this function.
func Replay(ctx context.Context, src Source, s Scenario, data []Case) (Report, error) {
	models, rows, cost, err := prepare(src, &s, data)
	if err != nil {
		return Report{}, err
	}
	folds, k := split(rows)
	if k < 2 {
		return Report{}, errors.New("This workload needs at least two independent groups. Choose all workloads or another study.")
	}
	r, err := replayPolicies(ctx, src, s, models, rows, cost, folds, k, true)
	if err != nil {
		return Report{}, err
	}
	r.summarize(rows, models)
	return r, nil
}

// Reuse the exact same held-out choices for a matched comparison. When
// only the measured controls are needed, do not fit or calibrate a model.
func replayPolicies(ctx context.Context, src Source, s Scenario, models []string, rows []Case, cost *float64, folds map[string]int, k int, all bool) (Report, error) {
	src.Illustrative = src.Illustrative || src.Suite == "sample" || src.Suite == "demo"
	r := Report{Source: src, Scenario: s, Tasks: len(rows), Groups: len(folds), Folds: k, EvaluationUSD: cost, ByFamily: map[string]Calibration{},
		Policies: []Policy{
			{Key: "reference", Label: "Reference"},
			{Key: "fixed", Label: "Cheapest fixed"},
			{Key: "rules", Label: "Workload rules"},
			{Key: "learned", Label: "Learned selection"},
			{Key: "shuffle", Label: "Matched shuffle"},
			{Key: "escalation", Label: "Verified escalation"},
		}}
	if !all {
		r.Policies = r.Policies[:learner]
	}
	for i := range r.Policies {
		r.Policies[i].Rows = make([]Row, len(rows))
	}
	share := num(0)
	if s.Volume > 0 {
		share = nil
		if cost != nil {
			share = num(*cost / float64(s.Volume))
		}
	}
	for fold := 1; fold <= k; fold++ {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		var training []Case
		var test []int
		for i, c := range rows {
			if folds[c.Group] == fold {
				test = append(test, i)
			} else {
				training = append(training, c)
			}
		}
		arms := trainArms(training, models, s, all)
		assigned := make([][]choice, len(rows))
		predicted := make([]map[string]float64, len(rows))
		byFamily := map[string][]int{}
		global := measured(arms, "", 0)
		for _, i := range test {
			c := rows[i]
			q := query{c.Family, c.X, c.Checks}
			assigned[i] = []choice{{id: models[0], reason: "Original fixed reference."}, global, measured(arms, q.family, s.RouterUSD)}
			if !all {
				continue
			}
			pick, probs := learned(arms, q, s)
			predicted[i] = probs
			assigned[i] = append(assigned[i], pick, choice{}, buffered(arms, q, s))
			byFamily[c.Family] = append(byFamily[c.Family], i)
		}
		for _, indices := range byFamily {
			perm := rand.New(rand.NewPCG(173, uint64(fold))).Perm(len(indices))
			for j, i := range indices {
				assigned[i][shuffle] = choice{id: assigned[indices[perm[j]]][learner].id, reason: "Randomized within this fold and workload, preserving learned model shares."}
			}
		}
		for _, i := range test {
			c := rows[i]
			for _, id := range models {
				if p, ok := predicted[i][id]; ok {
					o := c.Results[id]
					success := o.Correct && timely(o, s, s.RouterMS)
					r.Calibration.observe(p, success)
					cal := r.ByFamily[c.Family]
					cal.observe(p, success)
					r.ByFamily[c.Family] = cal
				}
			}
			for policy, pick := range assigned[i] {
				r.Policies[policy].Rows[i] = score(c, models[0], pick, policy, fold, s, share)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	return r, nil
}

func score(c Case, ref string, pick choice, policy, fold int, s Scenario, share *float64) Row {
	row := Row{Task: c.Task, Family: c.Family, Fold: fold, Model: pick.id, Reason: pick.reason, Changed: pick.id != ref, Probability: pick.probability, Abstained: pick.abstain}
	o := c.Results[pick.id]
	row.CostUSD = add(o.USD, num(s.ExtraUSD))
	if policy != reference {
		row.CostUSD = add(row.CostUSD, share)
	}
	delay := 0.0
	if policy >= rules {
		delay = s.RouterMS
		row.CostUSD = add(row.CostUSD, num(s.RouterUSD))
	}
	if policy == escalation && pick.id != ref {
		// All attempts are simulated. Only the check and elapsed time can trigger
		// the second attempt, never the grade or the reference's observed latency.
		row.Checked = true
		delay += s.CheckMS
		row.CostUSD = add(row.CostUSD, num(s.CheckUSD))
		if o.Accepted {
			row.FalseAccept = !o.Correct
			row.Reason = "Document check accepted the buffered answer."
			o.FirstMS = o.TotalMS
		} else if delay+o.TotalMS < math.Min(float64(s.FirstMS), float64(s.TotalMS)) {
			row.Escalated = true
			row.Reason = "Check rejected the first answer. Tried the reference once."
			delay += o.TotalMS
			o = c.Results[ref]
			row.CostUSD = add(row.CostUSD, add(o.USD, num(s.ExtraUSD)))
		} else {
			row.Reason = "Check rejected the answer after the output deadline. No retry."
			row.TotalMS = delay + o.TotalMS
			return row
		}
	}
	if o.FirstMS > 0 {
		row.FirstMS = delay + o.FirstMS
	}
	row.TotalMS = delay + o.TotalMS
	row.Correct = o.Correct
	row.OnTime = timely(o, s, delay)
	row.Success = row.Correct && row.OnTime
	return row
}
