package gateway

import (
	"fmt"
	"net/http"
	"slices"
	"time"

	"llmr.local/pkg/route"
)

func (g *Gateway) rolloutHandlers() {
	g.mux.HandleFunc("GET /admin/rollout", g.rolloutStatus)
	g.mux.HandleFunc("POST /admin/rollout/advance", g.advanceRollout)
	g.mux.HandleFunc("POST /admin/rollout/stop", g.stopRollout)
}

func (j rolloutJournal) status(p *PilotProfile, active int, now time.Time) RolloutStatus {
	r := RolloutStatus{Profile: p, Now: now, InFlight: active, Stages: append([]RolloutStage{}, j.Stages...), Reviews: []RolloutReview{}, Events: append([]RolloutEvent{}, j.Events...)}
	r.Gate = route.StageGate{Needed: route.ReviewTarget, Remaining: route.ReviewTarget}
	switch {
	case p == nil:
		r.Gate.Reason = "Start with a qualified invoice holdout in Compare."
	case p.Mode == "paused":
		r.Gate.Reason = p.Reason
		if len(j.Stages) > 0 {
			r.Gate.Remaining = max(0, route.ReviewTarget-j.Stages[len(j.Stages)-1].Reviewed)
		}
	case p.Mode == "shadow":
		r.Gate.Reason = "Complete a shadow request in Compare before starting the 1% pilot."
		if p.ShadowCount > 0 {
			r.Gate.Reason = "Review the shadow results in Compare to approve the 1% pilot."
		}
	default:
		st := j.stage(p)
		if st == nil {
			r.Gate.Reason = "Stage evidence is unavailable. Return to the pin."
			return r
		}
		r.Reviews = append(r.Reviews, j.Reviews...)
		evidence := route.StageEvidence{Percent: p.Percent, Completed: st.Completed, Reviewed: st.Reviewed, SpendUSD: st.Spend, ReferenceUSD: p.Baseline, InFlight: active, Expires: p.Expires}
		if st.LastSample != nil {
			evidence.LastSample = *st.LastSample
		}
		r.Gate = route.Gate(evidence, now)
		if st.Reviewed+len(j.Reviews) != min(route.ReviewTarget, st.Completed) || st.Started.After(now) || st.LastSample != nil && st.LastSample.Before(st.Started) {
			r.Gate.Ready = false
			r.Gate.Reason = "The stage review counts or timestamps are inconsistent. Check the gateway clock and journal."
		}
	}
	return r
}

func (g *Gateway) rolloutStatus(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	if r.URL.Query().Has("demo") {
		view, ok := rolloutExample(r.URL.Query().Get("demo"), now)
		if !ok {
			problem(w, 400, "invalid_example", "Choose collecting, waiting, ready, full or paused.")
			return
		}
		respond(w, view)
		return
	}
	s := g.store
	s.mu.RLock()
	cfg := s.snapshot()
	p := cfg.Experiment
	pending := 0
	var err error
	if p != nil {
		// Older profiles predate the explicit challenger destination field.
		if p.CandidateOrigin == "" {
			copy := *p
			for _, m := range cfg.Models {
				if m.ID == p.Candidate && m.Revision == p.CandidateRevision {
					copy.CandidateOrigin = m.BaseURL
				}
			}
			p = &copy
		}
		pending, err = s.pending(p.RunID)
		if p.Mode != "paused" {
			if e := g.validateProfile(p, cfg); e != nil {
				blocked := *p
				blocked.pause(e.Error())
				p = &blocked
			}
		}
	}
	view := s.progress.status(p, pending, now)
	s.mu.RUnlock()
	if err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	respond(w, view)
}

func (g *Gateway) advanceRollout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string `json:"version"`
		From    int    `json:"from"`
		To      int    `json:"to"`
	}
	if !bind(w, r, &in) {
		return
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	p := cfg.Experiment
	if p == nil || p.Mode != "pilot" || in.Version == "" || in.Version != p.Version || in.From != p.Percent || in.To <= 0 || in.To != route.NextPercent(p.Percent) {
		problem(w, 409, "stage_changed", "Refresh the rollout and approve only the next available stage.")
		return
	}
	if err := g.validateProfile(p, cfg); err != nil {
		problem(w, 409, "profile_blocked", err.Error())
		return
	}
	active, err := s.pending(p.RunID)
	if err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	gate := s.progress.status(p, active, time.Now().UTC()).Gate
	if !gate.Ready {
		problem(w, 409, "evidence_required", gate.Reason)
		return
	}
	next := *p
	next.Percent = in.To
	next.Reason = fmt.Sprintf("Operator approved %d%% of matching new invoices for the challenger. Other requests keep their existing routes.", in.To)
	cfg.Experiment = &next
	if err := s.save(cfg); err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	respond(w, object{"ok": true})
}

func (g *Gateway) stopRollout(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version string `json:"version"`
	}
	if !bind(w, r, &in) {
		return
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	if cfg.Experiment == nil || in.Version == "" || in.Version != cfg.Experiment.Version {
		problem(w, 409, "profile_changed", "Refresh the active rollout before returning to the pin.")
		return
	}
	cfg.Experiment = nil
	if err := s.save(cfg); err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	respond(w, object{"ok": true})
}

// Build a read-only example from the real gate. Synthetic IDs do not refer to
// any deployment, comparison, decision or profile in the user's gateway.
func rolloutExample(scenario string, now time.Time) (RolloutStatus, bool) {
	if !slices.Contains([]string{"collecting", "waiting", "ready", "full", "paused"}, scenario) {
		return RolloutStatus{}, false
	}
	p := &PilotProfile{Mode: "shadow", Version: "example", RunID: "example-run", Reference: "example-ref", ReferenceLabel: "Local reference", Candidate: "example-alt", CandidateLabel: "Compact", Origin: "Simulated", CandidateOrigin: "Simulated", ShadowCount: 14, First: 2000, Total: 15000, Limit: 256, Baseline: .008, Expires: now.Add(48 * time.Hour), Reason: "Reference answered the shadow requests."}
	var j rolloutJournal
	j.transition(nil, p, now.Add(-116*time.Hour))
	for i, percent := range []int{1, 5, 25, 100} {
		prev := *p
		p.Mode, p.Percent = "pilot", percent
		p.Reason = fmt.Sprintf("Approved %d%% of matching new invoices for Compact.", percent)
		start := now.Add(time.Duration(-110+32*i) * time.Hour)
		j.transition(&prev, p, start)
		completed, reviewed := 84, 60
		if percent == 5 {
			if scenario == "paused" {
				reviewed = 59
			}
			if scenario == "collecting" {
				completed, reviewed = 38, 30
			}
			if scenario == "waiting" {
				start = now.Add(-12 * time.Hour)
				j.Stages[i].Started = start
				j.Events[0].At = start
			}
		}
		for n := range completed {
			cost := .0032
			at := start.Add(time.Duration(n+1) * 6 * time.Minute)
			rec := Receipt{ID: fmt.Sprintf("example-%d-%03d", percent, n+1), Cost: &cost, FirstMS: float64(260 + n%23), TotalMS: float64(910 + n%43)}
			j.observe(p, rec, at)
			p.Measured += cost
			p.Served++
			if n < reviewed {
				j.Reviews = j.Reviews[:0]
				j.Stages[i].Reviewed++
			}
		}
		if percent == 5 && scenario != "full" {
			break
		}
	}
	if scenario == "paused" {
		prev := *p
		p.pause("A reviewer flagged an incorrect invoice. New jobs use the pin. Test a fresh holdout.")
		j.transition(&prev, p, now.Add(-time.Hour))
	}
	view := j.status(p, 0, now)
	view.Simulation = true
	return view, true
}
