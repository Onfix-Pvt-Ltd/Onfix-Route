package gateway

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

func missingFeedback(w http.ResponseWriter) {
	problem(w, 400, "feedback_required", "Supply a completed pilot decision ID and an explicit correctness result.")
}

// Only the original activation has these bindings. Old gateways may have
// queued reviews with no durable task digest. Operator reviews still work.
type sampleBinding struct {
	digest  string
	percent int
	verdict *OutcomeEvent
}

func (s *store) sampleBinding(id, version string) (sampleBinding, error) {
	var sample sampleBinding
	var raw []byte
	err := s.db.QueryRow("SELECT task_digest,percent,verdict FROM sample_outcomes WHERE id=? AND activation=?", id, version).Scan(&sample.digest, &sample.percent, &raw)
	if err == sql.ErrNoRows {
		return sample, nil
	}
	if err == nil && len(raw) > 0 {
		err = json.Unmarshal(raw, &sample.verdict)
	}
	return sample, err
}

// Both forms of review use one mutation path. The caller holds store.mu
// from the authority check through the transaction. A trusted correction
// can invalidate an operator's earlier positive review and vice versa.
func (g *Gateway) reviewOutcome(w http.ResponseWriter, in OutcomeRequest, trusted bool) {
	s := g.store
	cfg := s.snapshot()
	if cfg.Experiment == nil {
		problem(w, 409, "profile_changed", "There is no current profile for that review.")
		return
	}
	p := *cfg.Experiment
	j := s.progress.clone()
	id := in.DecisionID
	correct := in.Result == "correct"
	idx := slices.IndexFunc(j.Reviews, func(v RolloutReview) bool { return v.ID == id })
	approvedAt, approved := j.Approved[id]
	rec, err := s.findReceipt(id)
	sample, bindErr := s.sampleBinding(id, p.Version)
	if err != nil || bindErr != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	prior := rec.Grade
	percent := rec.PilotPercent
	if sample.percent != 0 {
		prior = sample.verdict
		percent = sample.percent
	}
	if trusted {
		digest := sample.digest
		if sample.percent == 0 && rec.Status == "completed" && rec.Experiment == p.Version && rec.PilotCandidate && rec.TaggedTask {
			digest = rec.Session
		}
		if j.Version != p.Version || !matches(digest, g.jobs.digest("session", []byte(in.TaskID))) {
			outcomeMissing(w)
			return
		}
		if prior != nil && prior.Source == "grader" && prior.EvaluatorVersion == in.EvaluatorVersion && prior.Result == in.Result {
			respond(w, OutcomeAck{Status: "duplicate", Source: "grader", Counted: approved && correct, Paused: p.Mode == "paused"})
			return
		}
		if p.Mode != "pilot" || g.validateProfile(&p, cfg) != nil {
			problem(w, 409, "profile_blocked", "The rollout is paused or expired. Refresh Outcomes.")
			return
		}
	} else if rec.ID != "" && (rec.Experiment != p.Version || rec.Status != "completed") || rec.ID == "" && idx < 0 && !approved {
		missingFeedback(w)
		return
	}
	reviewed := approved || rec.Reviewed != nil || prior != nil
	if p.Mode == "paused" || reviewed && correct {
		problem(w, 409, "already_reviewed", "This result has already been reviewed or the profile is paused. Refresh the rollout.")
		return
	}
	if !correct {
		if approved {
			for i := range j.Stages {
				if j.Stages[i].Percent == approvedAt && j.Stages[i].Reviewed > 0 {
					j.Stages[i].Reviewed--
				}
			}
			delete(j.Approved, id)
		}
		if idx >= 0 {
			j.Reviews = slices.Delete(j.Reviews, idx, idx+1)
		}
		p.pause("A reviewed invoice was incorrect. Automatic selection is paused. Test a fresh holdout.")
	} else if idx >= 0 {
		st := j.stage(&p)
		if st == nil || j.Reviews[idx].Percent != st.Percent || st.Completed <= st.Reviewed {
			problem(w, 409, "profile_changed", "The current review stage changed. Refresh the rollout.")
			return
		}
		st.Reviewed++
		j.Reviews = slices.Delete(j.Reviews, idx, idx+1)
		if j.Approved == nil {
			j.Approved = map[string]int{}
		}
		j.Approved[id] = st.Percent
	}
	source := "operator"
	if trusted {
		j.Grader.Locked = true
		source = "grader"
	}
	verdict := OutcomeEvent{DecisionID: id, Source: source, EvaluatorVersion: in.EvaluatorVersion, Result: in.Result, At: time.Now().UTC(), Percent: percent, Sampled: idx >= 0 || approved}
	cfg.Experiment = &p
	rec.Reviewed = &correct
	rec.Grade = &verdict
	err = s.commit(cfg, j, func(tx *sql.Tx) error {
		if !correct {
			if _, e := tx.Exec("INSERT OR IGNORE INTO frozen_runs(run) VALUES(?)", p.RunID); e != nil {
				return e
			}
		}
		if sample.percent != 0 {
			raw, e := json.Marshal(verdict)
			if e != nil {
				return e
			}
			if _, e = tx.Exec("UPDATE sample_outcomes SET verdict=? WHERE id=? AND activation=?", raw, id, p.Version); e != nil {
				return e
			}
		}
		if rec.ID != "" {
			n, e := updateReceipt(tx, rec)
			if e != nil {
				return e
			}
			// Non-sampled reviews rely on Activity retention. Always persist
			// an adverse verdict's quarantine even if the receipt just rotated.
			if n == 0 && sample.percent == 0 && correct && trusted {
				return sql.ErrNoRows
			}
		}
		return nil
	})
	if err != nil {
		if !correct {
			s.pauseInMemory(p.RunID)
		}
		if err == sql.ErrNoRows {
			outcomeMissing(w)
			return
		}
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	if !trusted {
		respond(w, object{"ok": true})
		return
	}
	status := "recorded"
	if reviewed {
		status = "corrected"
	}
	respond(w, OutcomeAck{Status: status, Source: source, Counted: correct && idx >= 0, Paused: p.Mode == "paused"})
}
