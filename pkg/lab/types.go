// Package lab replays complete, paired development trials offline. It has no
// inference client, serving configuration or ability to activate a policy.
package lab

import "time"

// Case contains only information available before dispatch plus a separate
// matrix of outcomes. The checker support bit depends on the document alone.
type Case struct {
	Task, Family, Group string
	X                   [6]float64
	Checks              bool
	Results             map[string]Outcome
}

type Outcome struct {
	Correct, Complete, Accepted bool
	FirstMS, TotalMS            float64
	USD                         *float64
}

type Model struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Source struct {
	ID           string     `json:"id"`
	Suite        string     `json:"suite"`
	CreatedAt    *time.Time `json:"created_at"`
	Tasks        int        `json:"tasks"`
	Models       []Model    `json:"models"`
	Families     []string   `json:"families"`
	FirstMS      int        `json:"first_ms"`
	TotalMS      int        `json:"total_ms"`
	Illustrative bool       `json:"illustrative"`
	Blocked      string     `json:"blocked"`
}

type Scenario struct {
	ID        string   `json:"id"`
	Family    string   `json:"family"`
	FirstMS   int      `json:"first_ms"`
	TotalMS   int      `json:"total_ms"`
	Volume    int      `json:"volume"`
	RouterUSD float64  `json:"router_usd"`
	RouterMS  float64  `json:"router_ms"`
	CheckUSD  float64  `json:"check_usd"`
	CheckMS   float64  `json:"check_ms"`
	ExtraUSD  float64  `json:"extra_usd"`
	Omit      []string `json:"omit"`
}

type Report struct {
	Source            Source                 `json:"source"`
	Scenario          Scenario               `json:"scenario"`
	Tasks             int                    `json:"tasks"`
	Groups            int                    `json:"groups"`
	Folds             int                    `json:"folds"`
	Advice            string                 `json:"advice"`
	EvaluationUSD     *float64               `json:"evaluation_usd"`
	PossibleSuccesses int                    `json:"possible_successes"`
	AvoidableUSD      *float64               `json:"avoidable_usd"`
	Policies          []Policy               `json:"policies"`
	Calibration       Calibration            `json:"calibration"`
	ByFamily          map[string]Calibration `json:"by_family"`
}

type Policy struct {
	Key           string         `json:"key"`
	Label         string         `json:"label"`
	Tasks         int            `json:"tasks"`
	Correct       int            `json:"correct"`
	OnTime        int            `json:"on_time"`
	Successful    int            `json:"successful"`
	TotalUSD      *float64       `json:"total_usd"`
	PerSuccessUSD *float64       `json:"per_success_usd"`
	Savings       *float64       `json:"savings"`
	Low           *float64       `json:"low"`
	High          *float64       `json:"high"`
	P95FirstMS    *float64       `json:"p95_first_ms"`
	P95TotalMS    *float64       `json:"p95_total_ms"`
	Abstentions   int            `json:"abstentions"`
	Attempts      int            `json:"attempts"`
	Checks        int            `json:"checks"`
	Escalations   int            `json:"escalations"`
	FalseAccepts  int            `json:"false_accepts"`
	Changed       int            `json:"changed"`
	Chosen        map[string]int `json:"chosen"`
	Rows          []Row          `json:"rows"`
}

type Row struct {
	Task        string   `json:"task"`
	Family      string   `json:"family"`
	Fold        int      `json:"fold"`
	Model       string   `json:"model"`
	Reason      string   `json:"reason"`
	Correct     bool     `json:"correct"`
	OnTime      bool     `json:"on_time"`
	Success     bool     `json:"success"`
	CostUSD     *float64 `json:"cost_usd"`
	FirstMS     float64  `json:"first_ms"`
	TotalMS     float64  `json:"total_ms"`
	Changed     bool     `json:"changed"`
	Probability *float64 `json:"probability"`
	Escalated   bool     `json:"escalated"`
	Checked     bool     `json:"checked"`
	Abstained   bool     `json:"abstained"`
	FalseAccept bool     `json:"false_accept"`
}

type Calibration struct {
	Predictions     int      `json:"predictions"`
	Brier           *float64 `json:"brier"`
	ConfidentErrors int      `json:"confident_errors"`
	Bins            []Bin    `json:"bins"`
}

type Bin struct {
	Lower     float64 `json:"lower"`
	Upper     float64 `json:"upper"`
	Count     int     `json:"count"`
	Predicted float64 `json:"predicted"`
	Observed  float64 `json:"observed"`
}
