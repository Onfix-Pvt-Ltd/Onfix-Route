package gateway

import "time"

// OutcomeRequest is the complete v1 wire format. A task id is compared in
// memory with the keyed identity of the original request, then discarded.
type OutcomeRequest struct {
	DecisionID       string `json:"decision_id"`
	TaskID           string `json:"task_id"`
	EvaluatorVersion string `json:"evaluator_version"`
	Result           string `json:"result"` // helpful, unhelpful, correct or incorrect
}

type OutcomeAck struct {
	Status  string `json:"status"`  // recorded, duplicate or corrected
	Source  string `json:"source"`  // rating or grader
	Counted bool   `json:"counted"` // this outcome contributes a correct review to the sample
	Paused  bool   `json:"paused"`
}

type OutcomeEvent struct {
	DecisionID       string    `json:"decision_id"`
	Source           string    `json:"source"` // rating, grader or operator
	EvaluatorVersion string    `json:"evaluator_version"`
	Result           string    `json:"result"`
	At               time.Time `json:"at"`
	Percent          int       `json:"percent"`
	Sampled          bool      `json:"sampled"`
}

type OutcomeStatus struct {
	Simulation       bool           `json:"simulation"`
	Endpoint         string         `json:"endpoint"`
	ProfileVersion   string         `json:"profile_version"` // empty unless a rollout exists
	Mode             string         `json:"mode"`            // off, shadow, pilot, paused
	Percent          int            `json:"percent"`
	Expires          *time.Time     `json:"expires_at"`
	GrantID          string         `json:"grant_id"`          // empty when no key
	EvaluatorVersion string         `json:"evaluator_version"` // locked after the first trusted result
	Locked           bool           `json:"locked"`
	Target           int            `json:"target"`
	Pending          int            `json:"pending"`  // completed sample decisions awaiting review at the current stage
	Reviewed         int            `json:"reviewed"` // current stage correct (operator and trusted combined)
	Graded           int            `json:"graded"`   // current stage correct by grader
	Helpful          int            `json:"helpful"`  // all retained Activity ratings
	Unhelpful        int            `json:"unhelpful"`
	Events           []OutcomeEvent `json:"events"` // newest first
}
