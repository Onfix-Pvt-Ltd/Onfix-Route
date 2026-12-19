package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"llmr.local/pkg/route"
)

func (g *Gateway) outcomeStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Has("demo") {
		if r.URL.Query().Get("demo") != "1" {
			problem(w, 400, "unknown_demo", "Use demo=1 for the simulated outcomes.")
			return
		}
		respond(w, outcomeExample(g.base, time.Now().UTC()))
		return
	}
	s := g.store
	s.mu.RLock()
	view, err := g.readOutcomes()
	s.mu.RUnlock()
	if err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	respond(w, view)
}

// Build a bounded view on demand. Ratings disappear with Activity. Sample
// verdicts survive there independently until the activation is stopped.
func (g *Gateway) readOutcomes() (OutcomeStatus, error) {
	s := g.store
	cfg := s.snapshot()
	j := s.progress
	v := OutcomeStatus{Endpoint: g.base + "/llmr/v1/outcomes", Mode: "off", Target: route.ReviewTarget, Events: []OutcomeEvent{}}
	if p := cfg.Experiment; p != nil {
		v.ProfileVersion = p.Version
		v.Mode = p.Mode
		v.Expires = &p.Expires
		if p.Mode != "paused" && g.validateProfile(p, cfg) != nil {
			v.Mode = "paused"
		}
		v.GrantID = j.Grader.ID
		v.EvaluatorVersion = j.Grader.Evaluator
		v.Locked = j.Grader.Locked
		if n := len(j.Stages); n != 0 {
			stage := j.Stages[n-1]
			v.Percent = stage.Percent
			v.Reviewed = stage.Reviewed
			v.Pending = len(j.Reviews)
		}
	}
	seen := map[string]bool{}
	if v.ProfileVersion != "" {
		rows, err := s.db.Query("SELECT verdict FROM sample_outcomes WHERE activation=? AND verdict IS NOT NULL", v.ProfileVersion)
		if err != nil {
			return v, err
		}
		defer rows.Close()
		for rows.Next() {
			var raw []byte
			if err := rows.Scan(&raw); err != nil {
				return v, err
			}
			var e OutcomeEvent
			if err := json.Unmarshal(raw, &e); err != nil {
				return v, err
			}
			seen[e.DecisionID] = true
			v.Events = append(v.Events, e)
		}
		if err := rows.Err(); err != nil {
			return v, err
		}
	}
	recs, err := s.receipts()
	if err != nil {
		return v, err
	}
	for _, rec := range recs {
		if rec.Rating != nil {
			if rec.Rating.Result == "helpful" {
				v.Helpful++
			} else {
				v.Unhelpful++
			}
			v.Events = append(v.Events, *rec.Rating)
		}
		if rec.Grade != nil && v.ProfileVersion != "" && rec.Experiment == v.ProfileVersion && !seen[rec.ID] {
			v.Events = append(v.Events, *rec.Grade)
		}
	}
	for _, e := range v.Events {
		if e.Source == "grader" && e.Result == "correct" && e.Sampled && e.Percent == v.Percent {
			v.Graded++
		}
	}
	slices.SortFunc(v.Events, func(a, b OutcomeEvent) int { return b.At.Compare(a.At) })
	return v, nil
}

func outcomeExample(base string, now time.Time) OutcomeStatus {
	end := now.Add(54 * time.Hour)
	v := OutcomeStatus{Simulation: true, Endpoint: base + "/llmr/v1/outcomes", ProfileVersion: "example", Mode: "pilot", Percent: 5, Expires: &end, GrantID: "example-grant", EvaluatorVersion: "invoice-v1", Locked: true, Target: route.ReviewTarget, Pending: 6, Reviewed: 45, Graded: 35, Helpful: 14, Unhelpful: 2}
	for i := range v.Reviewed {
		e := OutcomeEvent{DecisionID: fmt.Sprintf("example-invoice-%03d", v.Reviewed-i), At: now.Add(-time.Duration(1+i*8) * time.Minute), Source: "grader", Result: "correct", EvaluatorVersion: v.EvaluatorVersion, Percent: 5, Sampled: true}
		if i%4 == 2 && i < 40 {
			e.Source = "operator"
			e.EvaluatorVersion = ""
		}
		v.Events = append(v.Events, e)
	}
	for i := range v.Helpful + v.Unhelpful {
		e := OutcomeEvent{DecisionID: fmt.Sprintf("example-app-%03d", i+1), At: now.Add(-time.Duration(4+i*21) * time.Minute), Source: "rating", Result: "helpful", EvaluatorVersion: "app-v1"}
		if i == 1 || i == 12 {
			e.Result = "unhelpful"
		}
		v.Events = append(v.Events, e)
	}
	slices.SortFunc(v.Events, func(a, b OutcomeEvent) int { return b.At.Compare(a.At) })
	return v
}
