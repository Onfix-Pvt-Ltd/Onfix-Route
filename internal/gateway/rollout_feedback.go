package gateway

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// Settle the monitored admission, counters and Activity receipt together.
// A stop can race a completion. It must never resurrect a stopped activation,
// but a failing request still quarantines the report that authorized it.
func (g *Gateway) finishPilot(sel selection, rec Receipt, reason string) {
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	j := s.progress.clone()
	run := sel.pilot.RunID
	if active := cfg.Experiment; active != nil && active.Version == sel.pilot.Version && active.Mode != "paused" {
		p := *active
		if sel.ID == p.Candidate && rec.Cost != nil && p.Mode == "pilot" && reason == "" {
			p.Served++
			p.Measured += *rec.Cost
			reason = j.observe(&p, rec, time.Now().UTC())
			if reason == "" && p.Served >= 10 && p.Measured >= float64(p.Served)*p.Baseline {
				reason = "Average pilot spend reached the measured reference cost per success. Review prices and test again."
			}
		}
		if reason != "" {
			p.pause(reason)
		} else if rec.Shadow != "" && p.Mode == "shadow" {
			p.ShadowCount++
		}
		cfg.Experiment = &p
	}
	err := s.commit(cfg, j, func(tx *sql.Tx) error {
		if len(j.Reviews) > 0 && j.Reviews[0].ID == rec.ID {
			digest := ""
			if rec.TaggedTask {
				digest = rec.Session
			}
			if _, err := tx.Exec("INSERT INTO sample_outcomes(id,activation,task_digest,percent) VALUES(?,?,?,?)", rec.ID, j.Version, digest, j.Reviews[0].Percent); err != nil {
				return err
			}
		}
		if reason != "" {
			if _, err := tx.Exec("INSERT OR IGNORE INTO frozen_runs(run) VALUES(?)", run); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM pilot_pending WHERE id=? AND run=?", rec.ID, run); err != nil {
			return err
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO receipts(item) VALUES(?)", raw)
		return err
	})
	if err != nil {
		s.pauseInMemory(run)
		log.Print("Could not settle a monitored request. Check local gateway storage.")
	}
}

func (g *Gateway) feedback(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID      string `json:"id"`
		Correct *bool  `json:"correct"`
	}
	if !bind(w, r, &in) {
		return
	}
	if in.Correct == nil || in.ID == "" {
		missingFeedback(w)
		return
	}
	result := "incorrect"
	if *in.Correct {
		result = "correct"
	}
	g.store.mu.Lock()
	defer g.store.mu.Unlock()
	g.reviewOutcome(w, OutcomeRequest{DecisionID: in.ID, Result: result}, false)
}
