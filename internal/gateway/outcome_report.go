package gateway

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// ValidOutcomeTask checks that a task ID round-trips through an HTTP header.
func ValidOutcomeTask(id string) bool {
	if len(id) == 0 || len(id) > 256 || strings.TrimSpace(id) != id {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 32 || id[i] > 126 {
			return false
		}
	}
	return true
}

// The ledger gives session headers precedence. Never allow a task claim
// against a session, probe, count, or admin-only request.
func taggedTask(r *http.Request) bool {
	switch r.URL.Path {
	case "/v1/chat/completions", "/v1/responses", "/v1/messages":
	default:
		return false
	}
	if len(r.Header.Values("X-LLMR-Task")) != 1 || !ValidOutcomeTask(r.Header.Get("X-LLMR-Task")) {
		return false
	}
	for _, name := range []string{"Session-Id", "Thread-Id", "X-LLMR-Session", "X-Claude-Code-Session-Id"} {
		if len(r.Header.Values(name)) != 0 {
			return false
		}
	}
	return true
}

// Require four distinct, exactly named strings. In particular, a repeated
// result must never silently turn an incorrect grade into a positive one.
func readOutcome(body io.Reader) (OutcomeRequest, bool) {
	var v OutcomeRequest
	d := json.NewDecoder(body)
	fields := map[string]*string{"decision_id": &v.DecisionID, "task_id": &v.TaskID, "evaluator_version": &v.EvaluatorVersion, "result": &v.Result}
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return v, false
	}
	for d.More() {
		t, e := d.Token()
		name, ok := t.(string)
		if e != nil || !ok || fields[name] == nil || d.Decode(fields[name]) != nil {
			return v, false
		}
		delete(fields, name)
	}
	if t, e := d.Token(); e != nil || t != json.Delim('}') || len(fields) != 0 || d.Decode(new(any)) != io.EOF {
		return v, false
	}
	switch v.Result {
	case "helpful", "unhelpful", "correct", "incorrect":
	default:
		return v, false
	}
	return v, ValidOutcomeTask(v.TaskID) && ValidEvaluatorVersion(v.EvaluatorVersion) && len(v.DecisionID) > 0 && len(v.DecisionID) <= 128
}

func outcomeMissing(w http.ResponseWriter) {
	problem(w, 404, "decision_unavailable", "No matching completed task was found. Check the decision and task IDs after the response finishes.")
}

func outcomeAuthError(w http.ResponseWriter) {
	problem(w, 401, "invalid_outcome_key", "Use the app key for ratings or the active rollout's grader key for correctness.")
}

func (g *Gateway) reportOutcome(w http.ResponseWriter, r *http.Request) {
	s := g.store
	key := bearer(r)
	app := matches(key, s.key)
	if len(r.Header.Values("Authorization")) != 1 || r.Header.Get("X-Api-Key") != "" {
		outcomeAuthError(w)
		return
	}
	if !app {
		s.mu.RLock()
		trusted := s.progress.Grader.matches(key)
		s.mu.RUnlock()
		if !trusted {
			outcomeAuthError(w)
			return
		}
	}
	in, ok := readOutcome(http.MaxBytesReader(w, r.Body, 4096))
	if !ok {
		problem(w, 400, "invalid_outcome", "Send decision_id, task_id, evaluator_version and one result of helpful, unhelpful, correct or incorrect.")
		return
	}
	if app != (in.Result == "helpful" || in.Result == "unhelpful") {
		problem(w, 403, "outcome_scope", "Only the app can report ratings. Only the approved grader can report correctness.")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Recheck under the same lock as rotation, manual reviews and rollout
	// transitions. No gateway locks are held while receiving the body.
	if !app {
		a := s.progress.Grader
		if !a.matches(key) {
			outcomeAuthError(w)
			return
		}
		if a.Evaluator != in.EvaluatorVersion {
			problem(w, 409, "evaluator_changed", "Use the evaluator version associated with this key.")
			return
		}
		g.reviewOutcome(w, in, true)
		return
	}
	rec, err := s.findReceipt(in.DecisionID)
	if err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	if !rec.TaggedTask || rec.Status != "completed" || !matches(rec.Session, g.jobs.digest("session", []byte(in.TaskID))) {
		outcomeMissing(w)
		return
	}
	if rec.Rating != nil {
		if rec.Rating.Result == in.Result && rec.Rating.EvaluatorVersion == in.EvaluatorVersion {
			respond(w, OutcomeAck{Source: "rating", Status: "duplicate"})
		} else {
			problem(w, 409, "rating_exists", "This decision already has a rating.")
		}
		return
	}
	rec.Rating = &OutcomeEvent{DecisionID: in.DecisionID, Source: "rating", EvaluatorVersion: in.EvaluatorVersion, Result: in.Result, At: time.Now().UTC(), Percent: rec.PilotPercent}
	n, err := updateReceipt(s.db, rec)
	if err != nil {
		problem(w, 500, "storage", testStorage.Error())
	} else if n == 0 {
		outcomeMissing(w)
	} else {
		respond(w, OutcomeAck{Source: "rating", Status: "recorded"})
	}
}

// A missing Activity row is normal after cleanup. The independent rollout
// sample is checked separately and never recreated from user-supplied data.
func (s *store) findReceipt(id string) (Receipt, error) {
	var rec Receipt
	var raw []byte
	err := s.db.QueryRow("SELECT item FROM receipts WHERE json_extract(CAST(item AS TEXT),'$.id')=?", id).Scan(&raw)
	if err == sql.ErrNoRows {
		return rec, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &rec)
	}
	return rec, err
}

type receiptWriter interface {
	Exec(string, ...any) (sql.Result, error)
}

func updateReceipt(db receiptWriter, rec Receipt) (int64, error) {
	item, err := json.Marshal(rec)
	if err != nil {
		return 0, err
	}
	res, err := db.Exec("UPDATE receipts SET item=? WHERE json_extract(CAST(item AS TEXT),'$.id')=?", item, rec.ID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
