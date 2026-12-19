package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"llmr.local/pkg/route"
)

// Kept with the settings under store.mu. Counts, pending reviews and the
// activation they belong to must commit together, including on rollback.
type rolloutJournal struct {
	Grader   graderGrant
	Version  string
	Stages   []RolloutStage
	Reviews  []RolloutReview
	Approved map[string]int
	Recent   []float64
	Events   []RolloutEvent
}

func (j rolloutJournal) clone() rolloutJournal {
	j.Stages = slices.Clone(j.Stages)
	j.Reviews = slices.Clone(j.Reviews)
	j.Approved = maps.Clone(j.Approved)
	j.Recent = slices.Clone(j.Recent)
	j.Events = slices.Clone(j.Events)
	return j
}

func stageName(p *PilotProfile) string {
	if p == nil {
		return "Pin"
	}
	switch p.Mode {
	case "shadow":
		return "Shadow"
	case "pilot":
		return fmt.Sprintf("%d%%", p.Percent)
	default:
		return "Paused"
	}
}

func (j *rolloutJournal) transition(old, p *PilotProfile, at time.Time) {
	from, to := stageName(old), stageName(p)
	if p == nil && old == nil {
		return
	}
	if p != nil && p.Version != j.Version {
		// Also starts a fresh collection window for legacy 1% profiles. Existing
		// unreviewed receipts are never converted to evidence retroactively.
		*j = rolloutJournal{Version: p.Version, Events: j.Events}
		from = "Pin"
	}
	if from == to {
		return
	}
	var version, reason string
	if p == nil {
		version = old.Version
		reason = "Stopped by the operator. New jobs use the current pin."
		*j = rolloutJournal{Events: j.Events}
	} else {
		version, reason = p.Version, p.Reason
		if p.Mode == "pilot" {
			j.Stages = append(j.Stages, RolloutStage{Percent: p.Percent, Started: at})
			j.Reviews = nil
			j.Recent = nil
		}
	}
	j.Events = append([]RolloutEvent{{At: at, Version: version, From: from, To: to, Reason: reason}}, j.Events...)
	j.Events = j.Events[:min(len(j.Events), 20)]
}

// Save an optional receipt or quarantine in the same transaction as the
// profile and its review counters. Publish only after a successful commit.
func (s *store) commit(cfg settings, j rolloutJournal, extra func(*sql.Tx) error) error {
	cfg.checkProfile()
	j.transition(s.cfg.Experiment, cfg.Experiment, time.Now().UTC())
	raw, err := json.Marshal(diskConfig{Current: cfg, Previous: cfg.Previous, Key: s.key, Progress: j})
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Only sampled decisions need task matching beyond the Activity window.
	// The grant and all durable sample bindings belong to one activation.
	if j.Version != s.progress.Version {
		if _, err = tx.Exec("DELETE FROM sample_outcomes"); err != nil {
			return err
		}
	}
	if extra != nil {
		if err = extra(tx); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO config(id,snapshot) VALUES(1,?)", raw); err != nil {
		return errors.New("could not save gateway settings")
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.cfg, s.progress = cfg, j
	return nil
}

func (s *store) pending(run string) (int, error) {
	var n int
	err := s.db.QueryRow("SELECT count(*) FROM pilot_pending WHERE run=?", run).Scan(&n)
	return n, err
}

func (j *rolloutJournal) stage(p *PilotProfile) *RolloutStage {
	if p == nil || p.Mode != "pilot" || j.Version != p.Version || len(j.Stages) == 0 {
		return nil
	}
	st := &j.Stages[len(j.Stages)-1]
	if st.Percent != p.Percent {
		return nil
	}
	return st
}

func (j *rolloutJournal) observe(p *PilotProfile, r Receipt, now time.Time) string {
	st := j.stage(p)
	if st == nil {
		return "Rollout evidence is missing. Return to the pin and review the profile."
	}
	st.Completed++
	st.Spend += *r.Cost
	if st.Completed <= route.ReviewTarget {
		st.LastSample = &now
		sample := RolloutReview{ID: r.ID, At: now, Percent: p.Percent, FirstMS: r.FirstMS, TotalMS: r.TotalMS, Cost: *r.Cost}
		j.Reviews = append([]RolloutReview{sample}, j.Reviews...)
	}
	j.Recent = append(j.Recent, *r.Cost)
	if len(j.Recent) > 10 {
		j.Recent = j.Recent[len(j.Recent)-10:]
	}
	if len(j.Recent) == 10 {
		sum := 0.0
		for _, cost := range j.Recent {
			sum += cost
		}
		if sum >= 10*p.Baseline {
			return "The last ten challenger jobs reached the reference cost per success. Review usage and prices."
		}
	}
	return ""
}

// Preserve stop-on-error semantics even if the final durable write failed.
// On restart, unclosed admission markers quarantine the same report.
func (s *store) pauseInMemory(run string) {
	if current := s.cfg.Experiment; current != nil && current.RunID == run {
		p := *current
		p.pause("The rollout journal could not be saved. Check local storage before retesting.")
		s.cfg.Experiment = &p
	}
}
