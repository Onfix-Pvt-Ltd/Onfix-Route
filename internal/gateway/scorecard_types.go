package gateway

import (
	"llmr.local/eval/whole"
	"llmr.local/internal/study"
	"llmr.local/pkg/lab"
)

// ScorecardInput accepts evidence, never endpoints, model credentials or authority to deploy.
type ScorecardInput struct {
	Scenario   lab.Scenario `json:"scenario"`
	Candidate  string       `json:"candidate"`
	BudgetUSD  *float64     `json:"budget_usd,omitempty"`
	RouterJSON string       `json:"router_json,omitempty"`
	WholeJSON  string       `json:"whole_json,omitempty"`
	StudyJSON  string       `json:"study_json,omitempty"`
	Preset     string       `json:"preset,omitempty"`
	Incidents  []string     `json:"incidents,omitempty"`
}

type ScorecardReport struct {
	Whole          *ScorecardWhole       `json:"whole"`
	Study          *ScorecardStudy       `json:"study"`
	Schema         string                `json:"schema"`
	Source         lab.Source            `json:"source"`
	Scenario       lab.Scenario          `json:"scenario"`
	MatrixID       string                `json:"matrix_id"`
	Candidate      string                `json:"candidate"`
	CandidateLabel string                `json:"candidate_label"`
	Assigned       int                   `json:"assigned"`
	BudgetUSD      *float64              `json:"budget_usd"`
	Verdict        string                `json:"verdict"`
	Summary        string                `json:"summary"`
	Checks         []ScorecardCheck      `json:"checks"`
	Comparisons    []ScorecardComparison `json:"comparisons"`
	Incidents      []string              `json:"incidents"`
	Latency        *LatencyReport        `json:"latency"`
}

type ScorecardCheck struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Value  string `json:"value"`
	Target string `json:"target"`
	Detail string `json:"detail"`
	Next   string `json:"next"`
}

type ScorecardWhole struct {
	Simulated bool        `json:"simulated"`
	Candidate whole.Score `json:"candidate"`
	Baseline  whole.Score `json:"baseline"`
	Stopped   string      `json:"stopped,omitempty"`
	Passed    int         `json:"passed_checks"`
	Checks    int         `json:"checks"`
}

type ScorecardStudy struct {
	Recorded          int                `json:"recorded_visits"`
	Assigned          int                `json:"assigned_visits"`
	First             []study.Group      `json:"first_time"`
	Comparisons       []study.Comparison `json:"comparisons"`
	IncorrectRestores int                `json:"incorrect_restores"`
}

type ScorecardBound struct {
	Family string  `json:"family"`
	Lower  float64 `json:"lower"`
}

type ScorecardComparison struct {
	Bounds      []ScorecardBound   `json:"accuracy_screen"`
	Failed      int                `json:"failed"`
	Key         string             `json:"key"`
	Label       string             `json:"label"`
	Unsupported int                `json:"unsupported"`
	Overall     lab.MatchMetrics   `json:"overall"`
	Families    []lab.MatchMetrics `json:"families"`
	Budget      *lab.MatchBudget   `json:"budget"`
}
