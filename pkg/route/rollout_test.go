package route

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestStageGate(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	evidence := StageEvidence{
		Percent: 1, Completed: ReviewTarget, Reviewed: ReviewTarget,
		LastSample: now.Add(-ReviewDelay), Expires: now.Add(time.Hour),
		SpendUSD: 30, ReferenceUSD: 1,
	}
	for _, test := range []struct {
		name      string
		change    func(*StageEvidence)
		reason    string
		remaining int
	}{
		{"too few jobs", func(e *StageEvidence) { e.Completed, e.Reviewed = 59, 45 }, "1 more completed", 15},
		{"too few reviews", func(e *StageEvidence) { e.Reviewed-- }, "1 remaining", 1},
		{"delay boundary", func(e *StageEvidence) { e.LastSample = e.LastSample.Add(time.Nanosecond) }, "24-hour", 0},
		{"delay at expiry", func(e *StageEvidence) { e.LastSample = e.Expires.Add(-ReviewDelay) }, "expiry", 0},
		{"delay beyond expiry", func(e *StageEvidence) { e.LastSample = now }, "expiry", 0},
		{"in flight", func(e *StageEvidence) { e.InFlight = 1 }, "in flight", 0},
		{"expired", func(e *StageEvidence) { e.Expires = now }, "expired", 0},
		{"no expiry", func(e *StageEvidence) { e.Expires = time.Time{} }, "expired", 0},
		{"no completion time", func(e *StageEvidence) { e.LastSample = time.Time{} }, "completion time", 0},
		{"future completion time", func(e *StageEvidence) { e.LastSample = now.Add(time.Second) }, "completion time", 0},
		{"unsupported stage", func(e *StageEvidence) { e.Percent = 10 }, "supported", 0},
		{"terminal stage", func(e *StageEvidence) { e.Percent = 100 }, "Full rollout", 0},
		{"negative completed", func(e *StageEvidence) { e.Completed = -1 }, "invalid stage evidence", 0},
		{"negative reviewed", func(e *StageEvidence) { e.Reviewed = -1 }, "invalid stage evidence", 60},
		{"more reviews than jobs", func(e *StageEvidence) { e.Reviewed++ }, "invalid stage evidence", 0},
		{"negative in flight", func(e *StageEvidence) { e.InFlight = -1 }, "invalid stage evidence", 0},
		{"equal spend", func(e *StageEvidence) { e.SpendUSD = 60 }, "below", 0},
		{"higher spend", func(e *StageEvidence) { e.SpendUSD = 90 }, "below", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := evidence
			test.change(&e)
			g := Gate(e, now)
			if g.Ready || !strings.Contains(g.Reason, test.reason) || g.Needed != ReviewTarget || g.Remaining != test.remaining || g.Next != NextPercent(e.Percent) {
				t.Fatalf("unexpected gate: %+v", g)
			}
			if e.Completed < ReviewTarget && g.ReadyAt != nil {
				t.Fatalf("partial sample has a maturity time: %+v", g)
			}
		})
	}
	for _, percent := range []int{1, 5, 25} {
		e := evidence
		e.Percent = percent
		g := Gate(e, now)
		if !g.Ready || g.Next != NextPercent(percent) || g.Needed != ReviewTarget || g.Remaining != 0 || g.ReadyAt == nil || !g.ReadyAt.Equal(now) || g.Savings == nil || *g.Savings != .5 {
			t.Fatalf("stage %d should be ready at exact delay boundary: %+v", percent, g)
		}
	}
	evidence.Completed = 90
	evidence.SpendUSD = 90
	g := Gate(evidence, now)
	if g.Ready || g.Savings == nil || *g.Savings != 0 {
		t.Fatalf("all completed jobs must affect savings: %+v", g)
	}
	evidence.SpendUSD = 45
	if g := Gate(evidence, now); !g.Ready || g.Savings == nil || *g.Savings != .5 {
		t.Fatalf("completed jobs beyond the review sample should count toward mean spend: %+v", g)
	}
}

func TestStageGateInvalidCosts(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	evidence := StageEvidence{
		Percent: 1, Completed: 60, Reviewed: 60,
		LastSample: now.Add(-ReviewDelay), Expires: now.Add(time.Hour),
		SpendUSD: 30, ReferenceUSD: 1,
	}
	for _, invalid := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, change := range []func(*StageEvidence){
			func(e *StageEvidence) { e.ReferenceUSD = invalid },
			func(e *StageEvidence) { e.SpendUSD = invalid },
		} {
			e := evidence
			change(&e)
			if g := Gate(e, now); g.Ready || g.Savings != nil {
				t.Fatalf("invalid cost %v accepted: %+v", invalid, g)
			}
		}
	}
	free := evidence
	free.ReferenceUSD = 0
	if g := Gate(free, now); g.Ready || g.Savings != nil {
		t.Fatalf("zero reference cost accepted: %+v", g)
	}
	free = evidence
	free.SpendUSD = 0
	if g := Gate(free, now); !g.Ready || g.Savings == nil || *g.Savings != 1 {
		t.Fatalf("free challenger should qualify: %+v", g)
	}
	evidence.ReferenceUSD = math.SmallestNonzeroFloat64
	if g := Gate(evidence, now); g.Ready || g.Savings != nil {
		t.Fatalf("nonfinite savings accepted: %+v", g)
	}
}

func TestStageProgression(t *testing.T) {
	for current, next := range map[int]int{1: 5, 5: 25, 25: 100, 100: 0, 0: 0, -1: 0, 2: 0, 99: 0, 101: 0} {
		if actual := NextPercent(current); actual != next {
			t.Fatalf("next stage from %d is %d, expected %d", current, actual, next)
		}
	}
	for i := range 1000 {
		session := fmt.Sprint(i)
		previous := false
		for percent := 1; percent != 0; percent = NextPercent(percent) {
			selected := Cohort("pilot", session, percent)
			if selected != Cohort("pilot", session, percent) || previous && !selected || percent == 100 && !selected {
				t.Fatalf("invalid cohort progression for session %s at %d%%", session, percent)
			}
			previous = selected
		}
	}
}
