package route

import (
	"fmt"
	"math"
	"time"
)

const (
	ReviewTarget = 60
	ReviewDelay  = 24 * time.Hour
)

// NextPercent gives the next supported rollout stage. Zero means that there
// is no advance from the current percentage.
func NextPercent(current int) int {
	switch current {
	case 1:
		return 5
	case 5:
		return 25
	case 25:
		return 100
	default:
		return 0
	}
}

// StageEvidence describes the current stage. Reviewed counts unique correct
// reviews in the required sample. LastSample is the completion time of the
// last job in that sample, and SpendUSD includes all completed candidate jobs.
type StageEvidence struct {
	Percent, Completed, Reviewed int
	LastSample                   time.Time
	SpendUSD, ReferenceUSD       float64
	InFlight                     int
	Expires                      time.Time
}

type StageGate struct {
	Next      int        `json:"next"`
	Ready     bool       `json:"ready"`
	Reason    string     `json:"reason"`
	Needed    int        `json:"needed"`
	ReadyAt   *time.Time `json:"ready_at"`
	Remaining int        `json:"remaining"`
	Savings   *float64   `json:"savings"`
}

// Gate evaluates the evidence required for a manual increase. The caller
// supplies stage-specific observations and the current time.
func Gate(e StageEvidence, now time.Time) StageGate {
	g := StageGate{Next: NextPercent(e.Percent), Needed: ReviewTarget}
	if e.Reviewed < 0 {
		g.Remaining = ReviewTarget
	} else {
		g.Remaining = max(ReviewTarget-e.Reviewed, 0)
	}
	if e.Completed >= ReviewTarget && !e.LastSample.IsZero() && !e.LastSample.After(now) {
		readyAt := e.LastSample.Add(ReviewDelay)
		g.ReadyAt = &readyAt
	}
	if e.Completed > 0 && finiteNonnegative(e.SpendUSD) && e.ReferenceUSD > 0 && finiteNonnegative(e.ReferenceUSD) {
		savings := 1 - (e.SpendUSD/float64(e.Completed))/e.ReferenceUSD
		if !math.IsInf(savings, 0) && !math.IsNaN(savings) {
			g.Savings = &savings
		}
	}
	// Expiry is exclusive, while the end of the review delay is inclusive.
	switch {
	case e.Percent == 100:
		g.Reason = "Full rollout reached. No further increase is available."
	case g.Next == 0:
		g.Reason = "Choose a supported current rollout stage."
	case now.IsZero() || !now.Before(e.Expires):
		g.Reason = "Rollout authorization has expired or is invalid."
	case e.Completed < 0 || e.Reviewed < 0 || e.Reviewed > e.Completed || e.Reviewed > ReviewTarget || e.InFlight < 0:
		g.Reason = "Resolve invalid stage evidence before increasing."
	case e.Completed < ReviewTarget:
		g.Reason = fmt.Sprintf("Wait for %d more completed challenger tasks.", ReviewTarget-e.Completed)
		if e.Completed == ReviewTarget-1 {
			g.Reason = "Wait for 1 more completed challenger task."
		}
	case g.ReadyAt == nil:
		g.Reason = "Resolve the missing or invalid completion time of the review sample."
	case !g.ReadyAt.Before(e.Expires):
		g.Reason = "The review delay ends at or after rollout expiry."
	case g.Remaining > 0:
		g.Reason = fmt.Sprintf("Complete the %d remaining correctness reviews.", g.Remaining)
		if g.Remaining == 1 {
			g.Reason = "Complete the 1 remaining correctness review."
		}
	case now.Before(*g.ReadyAt):
		g.Reason = "Wait for the 24-hour review delay to end."
	case e.InFlight > 0:
		g.Reason = "Wait for monitored requests in flight to finish."
	case g.Savings == nil:
		g.Reason = "Resolve missing or invalid cost evidence."
	case *g.Savings <= 0:
		g.Reason = "Mean candidate spend must fall below the reference cost per success."
	default:
		g.Ready = true
		g.Reason = fmt.Sprintf("Stage evidence permits a manual increase to %d%%.", g.Next)
	}
	return g
}
