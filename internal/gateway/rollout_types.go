package gateway

import (
	"time"

	"llmr.local/pkg/route"
)

// Only the first review cohort of each stage needs a durable work list.
// It survives normal Activity rotation. No customer content or task IDs.
type RolloutReview struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Percent int       `json:"percent"`
	FirstMS float64   `json:"first_ms"`
	TotalMS float64   `json:"total_ms"`
	Cost    float64   `json:"cost_usd"`
}

type RolloutStage struct {
	Percent    int        `json:"percent"`
	Started    time.Time  `json:"started_at"`
	Completed  int        `json:"completed"`
	Reviewed   int        `json:"reviewed"`
	Spend      float64    `json:"spend_usd"`
	LastSample *time.Time `json:"last_sample_at"`
}

type RolloutEvent struct {
	At      time.Time `json:"at"`
	Version string    `json:"version"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	Reason  string    `json:"reason"`
}

type RolloutStatus struct {
	Simulation bool            `json:"simulation"`
	Now        time.Time       `json:"now"`
	Profile    *PilotProfile   `json:"profile"`
	Gate       route.StageGate `json:"gate"`
	InFlight   int             `json:"in_flight"`
	Stages     []RolloutStage  `json:"stages"`
	Reviews    []RolloutReview `json:"reviews"`
	Events     []RolloutEvent  `json:"events"`
}
