package lab

// MatchRequest compares a held-out Lab policy with a built-in control or
// another router's frozen choices. The optional budget is for offline replay.
type MatchRequest struct {
	Scenario  Scenario `json:"scenario"`
	Candidate string   `json:"candidate"`
	Baseline  string   `json:"baseline"`
	BudgetUSD *float64 `json:"budget_usd"`
	FileJSON  string   `json:"file_json,omitempty"`
}

// MatchFile doubles as the blank routing worksheet and completed import.
// It intentionally contains no grades, features, prompts or group labels.
type MatchFile struct {
	Schema    string        `json:"schema"`
	MatrixID  string        `json:"matrix_id"`
	Router    string        `json:"router"`
	Version   string        `json:"version"`
	Mode      string        `json:"mode"`
	Models    []string      `json:"models"`
	Decisions []MatchChoice `json:"decisions"`
}

type MatchChoice struct {
	Task        string   `json:"task"`
	Family      string   `json:"family"`
	Status      string   `json:"status"` // routed, failed or unsupported
	Model       string   `json:"model"`
	DecisionMS  *float64 `json:"decision_ms"`
	DecisionUSD *float64 `json:"decision_usd"`
	ExtraCalls  *int     `json:"extra_calls"`
}

type MatchSide struct {
	Correct       int      `json:"correct"`
	OnTime        int      `json:"on_time"`
	Successful    int      `json:"successful"`
	TotalUSD      *float64 `json:"total_usd"`
	PerSuccessUSD *float64 `json:"per_success_usd"`
	P95FirstMS    *float64 `json:"p95_first_ms"`
	P95TotalMS    *float64 `json:"p95_total_ms"`
	ModelCalls    int      `json:"model_calls"`
	ExtraCalls    int      `json:"extra_calls"`
	DecisionMS    float64  `json:"decision_ms"`  // sum
	DecisionUSD   float64  `json:"decision_usd"` // sum
}

type MatchMetrics struct {
	Family        string    `json:"family"` // "all" for overall
	Tasks         int       `json:"tasks"`
	Groups        int       `json:"groups"`
	Candidate     MatchSide `json:"candidate"`
	Baseline      MatchSide `json:"baseline"`
	Both          int       `json:"both"`
	CandidateOnly int       `json:"candidate_only"`
	BaselineOnly  int       `json:"baseline_only"`
	Neither       int       `json:"neither"`
	Changed       int       `json:"changed"`
	AccuracyDelta float64   `json:"accuracy_delta"` // candidate minus baseline, fraction
	AccuracyLow   *float64  `json:"accuracy_low"`
	AccuracyHigh  *float64  `json:"accuracy_high"`
	Savings       *float64  `json:"savings"` // one minus ratio of costs per success
	SavingsLow    *float64  `json:"savings_low"`
	SavingsHigh   *float64  `json:"savings_high"`
}

type MatchSpend struct {
	Attempted  int     `json:"attempted"`
	Correct    int     `json:"correct"`
	Successful int     `json:"successful"`
	SpentUSD   float64 `json:"spent_usd"`
}

type MatchBudget struct {
	LimitUSD  float64    `json:"limit_usd"`
	Candidate MatchSpend `json:"candidate"`
	Baseline  MatchSpend `json:"baseline"`
}

// MatchArm adds per-task overhead to the scored Lab row. The row timings
// and cost already include the overhead. A failed router has no model call.
type MatchArm struct {
	Row
	DecisionMS  float64 `json:"decision_ms"`
	DecisionUSD float64 `json:"decision_usd"`
	ExtraCalls  int     `json:"extra_calls"`
}

type MatchPair struct {
	Task      string   `json:"task"`
	Family    string   `json:"family"`
	Group     string   `json:"-"`
	Candidate MatchArm `json:"candidate"`
	Baseline  MatchArm `json:"baseline"`
}

type MatchReport struct {
	Source         Source         `json:"source"`
	Scenario       Scenario       `json:"scenario"`
	MatrixID       string         `json:"matrix_id"`
	CandidateKey   string         `json:"candidate_key"`
	BaselineKey    string         `json:"baseline_key"`
	CandidateLabel string         `json:"candidate_label"`
	BaselineLabel  string         `json:"baseline_label"`
	Assigned       int            `json:"assigned"`
	Unsupported    []string       `json:"unsupported"`
	Failed         int            `json:"failed"`
	Overall        MatchMetrics   `json:"overall"`
	Families       []MatchMetrics `json:"families"`
	Budget         *MatchBudget   `json:"budget"`
	BudgetUSD      *float64       `json:"budget_usd"`
	Shuffle        *MatchSide     `json:"shuffle"` // same baseline mix randomized within fold and workload
	Finding        string         `json:"finding"`
	Rows           []MatchPair    `json:"rows"`
}
