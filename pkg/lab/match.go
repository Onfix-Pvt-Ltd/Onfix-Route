package lab

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
)

// The two policies may choose at most one deployment per task. An observed
// failure is a scored outcome. Only advance-declared lack of support removes
// a task from both sides, after the built-in choices have been frozen.
func Match(ctx context.Context, src Source, req MatchRequest, data []Case) (MatchReport, error) {
	if err := ctx.Err(); err != nil {
		return MatchReport{}, err
	}
	input, err := prepareMatch(src, req.Scenario, data)
	if err != nil {
		return MatchReport{}, err
	}
	if b := req.BudgetUSD; b != nil && !bounded(*b, 1e9) {
		return MatchReport{}, errors.New("Use a shared budget from zero to one billion USD or leave it empty.")
	}
	if req.Candidate == "" {
		req.Candidate = "rules"
	}
	if req.Baseline == "" {
		req.Baseline = "reference"
	}
	for _, key := range []*string{&req.Candidate, &req.Baseline} {
		if *key == "model:"+input.models[0] {
			*key = "reference"
		}
	}
	if req.Candidate == req.Baseline {
		return MatchReport{}, errors.New("Choose two different strategies.")
	}
	if (req.FileJSON != "") != (req.Baseline == "import") || req.Candidate == "import" {
		return MatchReport{}, errors.New("Choose an imported baseline and supply its completed worksheet together.")
	}
	var file MatchFile
	if req.Baseline == "import" {
		file, err = input.parseFile(req.FileJSON)
		if err != nil {
			return MatchReport{}, err
		}
	}
	// A direct fixed deployment and an imported worksheet need no fitting.
	needRules, needFit := false, false
	for _, k := range []string{req.Candidate, req.Baseline} {
		switch k {
		case "reference", "import":
		case "fixed", "rules":
			needRules = true
		case "learned", "shuffle":
			needFit = true
		default:
			id, ok := strings.CutPrefix(k, "model:")
			if !ok || !slices.Contains(input.models, id) {
				return MatchReport{}, errors.New("Choose a single-choice Lab policy or a retained deployment. Verified escalation needs a separate multi-attempt experiment.")
			}
		}
	}
	src.Illustrative = src.Illustrative || src.Suite == "sample" || src.Suite == "demo"
	var policies []Policy
	if needFit || needRules {
		r, err := replayPolicies(ctx, src, input.scenario, input.models, input.cases, input.bill, input.folds, min(len(input.folds), 5), needFit)
		if err != nil {
			return MatchReport{}, err
		}
		policies = r.Policies
	}
	r := MatchReport{Source: src, Scenario: input.scenario, MatrixID: input.sheet.MatrixID, CandidateKey: req.Candidate, BaselineKey: req.Baseline, Assigned: len(input.cases), Unsupported: []string{}, BudgetUSD: req.BudgetUSD}
	share := num(0)
	if v := input.scenario.Volume; v > 0 {
		share = nil
		if input.bill != nil {
			share = num(*input.bill / float64(v))
		}
	}
	var candidate, baseline []MatchArm
	r.CandidateLabel, candidate = input.choices(req.Candidate, src, policies, file, share)
	r.BaselineLabel, baseline = input.choices(req.Baseline, src, policies, file, share)
	families := map[string][]MatchPair{}
	var keys []string
	for i, c := range input.cases {
		if req.Baseline == "import" {
			switch file.Decisions[i].Status {
			case "unsupported":
				r.Unsupported = append(r.Unsupported, c.Task)
				continue
			case "failed":
				r.Failed++
			}
		}
		pair := MatchPair{Task: c.Task, Family: c.Family, Group: c.Group, Candidate: candidate[i], Baseline: baseline[i]}
		r.Rows = append(r.Rows, pair)
		if _, ok := families[c.Family]; !ok {
			keys = append(keys, c.Family)
		}
		families[c.Family] = append(families[c.Family], pair)
	}
	if err := ctx.Err(); err != nil {
		return MatchReport{}, err
	}
	r.Overall = matchMetrics("all", r.Rows)
	slices.Sort(keys)
	for _, k := range keys {
		if err := ctx.Err(); err != nil {
			return MatchReport{}, err
		}
		r.Families = append(r.Families, matchMetrics(k, families[k]))
	}
	if req.BudgetUSD != nil {
		r.Budget = matchBudget(r.Rows, *req.BudgetUSD)
	}
	control := input.control(r.Rows, req.Baseline, share)
	r.Shuffle = &control
	r.Finding = r.summary() + r.finding()
	return r, ctx.Err()
}

func (input matchInput) choices(key string, src Source, policies []Policy, file MatchFile, share *float64) (string, []MatchArm) {
	out := make([]MatchArm, len(input.cases))
	for _, p := range policies {
		if p.Key != key {
			continue
		}
		for i, v := range p.Rows {
			out[i].Row = v
			if key != "reference" && key != "fixed" {
				out[i].DecisionMS = input.scenario.RouterMS
				out[i].DecisionUSD = input.scenario.RouterUSD
			}
		}
		return p.Label, out
	}
	if key == "import" {
		for i, d := range file.Decisions {
			if d.Status == "unsupported" {
				continue
			}
			a := MatchArm{DecisionMS: *d.DecisionMS, DecisionUSD: *d.DecisionUSD, ExtraCalls: *d.ExtraCalls}
			c := input.cases[i]
			if d.Status == "failed" {
				a.Row = Row{Task: c.Task, Family: c.Family, Fold: input.folds[c.Group], Reason: "The router did not select a deployment.", TotalMS: a.DecisionMS, CostUSD: add(share, num(a.DecisionUSD))}
			} else {
				a.Row = input.direct(c, d.Model, "Imported route.", a, share)
			}
			out[i] = a
		}
		return fmt.Sprintf("%s · %s · %s", file.Router, file.Version, file.Mode), out
	}
	id, label := src.Models[0].ID, "Reference"
	if key != "reference" {
		id = strings.TrimPrefix(key, "model:")
		for _, m := range src.Models {
			if m.ID == id {
				label = "Fixed · " + m.Label
			}
		}
	} else {
		share = num(0)
	}
	for i, c := range input.cases {
		out[i].Row = input.direct(c, id, "Fixed deployment for all tasks.", MatchArm{}, share)
	}
	return label, out
}

// A supplied per-task overhead replaces the Lab's routing assumption for
// that side. score adds both model and decision costs exactly once.
func (input matchInput) direct(c Case, id, reason string, a MatchArm, share *float64) Row {
	s := input.scenario
	s.RouterMS, s.RouterUSD = a.DecisionMS, a.DecisionUSD
	return score(c, input.models[0], choice{id: id, reason: reason}, rules, input.folds[c.Group], s, share)
}

// Shuffle only successful selections, keeping failures in place and
// preserving shares, task-specific overhead, workload and test fold.
func (input matchInput) control(rows []MatchPair, key string, share *float64) MatchSide {
	if key == "reference" {
		share = num(0)
	}
	cases := map[string]Case{}
	for _, c := range input.cases {
		cases[c.Task] = c
	}
	type stratum struct {
		family string
		fold   int
	}
	buckets := map[stratum][]int{}
	out := make([]MatchArm, len(rows))
	for i, p := range rows {
		out[i] = p.Baseline
		if p.Baseline.Model == "" {
			continue
		}
		k := stratum{p.Family, p.Baseline.Fold}
		buckets[k] = append(buckets[k], i)
	}
	for k, indices := range buckets {
		perm := rand.New(rand.NewPCG(839, uint64(k.fold))).Perm(len(indices))
		for j, i := range indices {
			id := rows[indices[perm[j]]].Baseline.Model
			out[i].Row = input.direct(cases[rows[i].Task], id, "Shuffled route.", out[i], share)
		}
	}
	return matchTotals(out)
}

func (r MatchReport) summary() string {
	m := r.Overall
	if b := r.Budget; b != nil {
		return fmt.Sprintf("With $%g each, the candidate delivered %d correct, on-time answers and the baseline delivered %d. ", b.LimitUSD, b.Candidate.Successful, b.Baseline.Successful)
	}
	result := fmt.Sprintf("The candidate succeeded on %d of %d paired tasks versus %d for the baseline", m.Candidate.Successful, m.Tasks, m.Baseline.Successful)
	if m.Savings != nil {
		s := *m.Savings
		switch {
		case s >= 0.0005:
			result += fmt.Sprintf(" at %.1f%% lower cost per success", s*100)
		case s <= -0.0005:
			result += fmt.Sprintf(" at %.1f%% higher cost per success", -s*100)
		default:
			result += " at nearly identical cost per success"
		}
	}
	return result + ". "
}

func (r MatchReport) finding() string {
	m := r.Overall
	switch {
	case len(r.Unsupported) > 0:
		return fmt.Sprintf("Coverage differs. Both sides are scored on %d of %d tasks. Review the excluded tasks before interpreting the result.", m.Tasks, r.Assigned)
	case r.Failed > 0:
		return fmt.Sprintf("The imported router failed to select a model on %d tasks. Those failures and their routing costs are included.", r.Failed)
	case m.Candidate.Successful == 0 || m.Baseline.Successful == 0:
		return "One strategy has no successful tasks. Check the errors and deadlines before comparing cost per success."
	case m.Candidate.TotalUSD == nil || m.Baseline.TotalUSD == nil:
		return "Some charges are unknown. Check missing usage before interpreting the cost or budget."
	case m.Changed == 0 && m.CandidateOnly+m.BaselineOnly == 0:
		return "Both strategies picked the same models and succeeded on the same tasks. Check routing overhead before adding complexity."
	case m.Groups < 10:
		return "Too few independent groups for a paired range. Collect more development cases before drawing conclusions."
	case r.Source.Illustrative:
		return "These simulated results illustrate the method. Try a development run with your own models."
	}
	for _, f := range r.Families {
		if f.Candidate.Correct*100 < f.Tasks*95 || f.Candidate.OnTime*100 < f.Tasks*95 || (f.Candidate.Correct-f.Baseline.Correct)*100 < -f.Tasks {
			return "The candidate missed a quality or timing target in at least one workload. Inspect that workload before considering any savings."
		}
	}
	if m.Savings == nil {
		return "There is no valid relative cost comparison. Check the baseline price and successful tasks."
	}
	if m.AccuracyLow == nil || *m.AccuracyLow < -.01 || m.SavingsLow == nil || *m.SavingsLow <= 0 {
		return "The paired results leave uncertainty about quality or savings. Keep the current route while you gather more evidence."
	}
	for _, f := range r.Families {
		if f.AccuracyLow == nil || *f.AccuracyLow < -.01 {
			return "At least one workload needs more evidence to rule out a drop in accuracy. Review the workload results."
		}
	}
	return "The candidate looks promising on this development set. Check the result on fresh independent tasks before changing any route."
}
