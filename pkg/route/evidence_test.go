package route

import (
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func evidenceMoney(v float64) *float64 { return &v }

func matchedInvoice(n int) []Observation {
	rows := make([]Observation, 0, 2*n)
	for i := range n {
		for _, model := range []string{"reference", "alternative"} {
			cost := .01
			if model == "alternative" {
				cost = .004
			}
			rows = append(rows, Observation{
				Task: fmt.Sprint(i), Family: "invoice", ID: model,
				Correct: true, OnTime: true, CostUSD: evidenceMoney(cost), FirstMS: 50, TotalMS: 100,
			})
		}
	}
	return rows
}

func TestExactBinomialLower(t *testing.T) {
	if actual := Lower(30, 30); math.Abs(actual-.9049661471446958) > 1e-12 {
		t.Fatalf("30/30 lower bound = %.15f", actual)
	}
	if Lower(58, 58) >= .95 || Lower(59, 59) < .95 {
		t.Fatal("wrong number of perfect independent observations needed")
	}
	if actual := Lower(8, 10); math.Abs(actual-.4930986989367976) > 1e-9 {
		t.Fatalf("8/10 lower bound = %.15f", actual)
	}
	if actual := Lower(1, 10000); math.Abs(actual-(1-math.Pow(.95, 1.0/10000))) > 1e-12 {
		t.Fatalf("extreme lower bound = %.15f", actual)
	}
	if Lower(0, 10) != 0 || Lower(11, 10) != 0 || Lower(0, 0) != 0 {
		t.Fatal("empty or malformed observations produced positive evidence")
	}
}

func TestEvidenceEligibility(t *testing.T) {
	const reference = "reference"
	for _, n := range []int{12, 30, 59, 300} {
		e := Evaluate(matchedInvoice(n), reference, true, nil)[1]
		if e.Eligible || !strings.Contains(e.Reason, "Insufficient") {
			t.Fatalf("perfect but small holdout (%d tasks) qualified: %+v", n, e)
		}
	}
	rows := matchedInvoice(500)
	development := Evaluate(rows, reference, false, nil)[1]
	if development.Eligible || !strings.Contains(development.Reason, "holdout") {
		t.Fatalf("development run qualified: %+v", development)
	}
	e := Evaluate(rows, reference, true, evidenceMoney(.12))[1]
	if !e.Eligible || e.Tasks != 500 || e.Both != 500 || e.Successful != 500 || e.LossUpper > .01 {
		t.Fatalf("perfect confirmatory run failed: %+v", e)
	}
	if e.Savings == nil || math.Abs(*e.Savings-.6) > 1e-12 || e.BreakEven == nil || *e.BreakEven != 20 {
		t.Fatalf("unexpected economics: savings=%v breakEven=%v", e.Savings, e.BreakEven)
	}
	if e.P95FirstMS != 50 || e.P95TotalMS != 100 || e.QualityLower >= Lower(500, 500) {
		t.Fatalf("unexpected latency or confidence adjustment: %+v", e)
	}
	for _, scenario := range []struct {
		name string
		edit func([]Observation) []Observation
	}{
		{"missing observation", func(r []Observation) []Observation { return r[:len(r)-1] }},
		{"duplicate observation", func(r []Observation) []Observation { return append(r, r[1]) }},
		{"unresolved usage", func(r []Observation) []Observation { r[1].CostUSD = nil; return r }},
		{"negative charge", func(r []Observation) []Observation { r[1].CostUSD = evidenceMoney(-1); return r }},
		{"nonfinite charge", func(r []Observation) []Observation { r[1].CostUSD = evidenceMoney(math.NaN()); return r }},
		{"invalid timing", func(r []Observation) []Observation { r[1].TotalMS = math.Inf(1); return r }},
		{"drifting quality", func(r []Observation) []Observation { r[1].Failure = "incorrect"; return r }},
		{"unrelated candidate", func(r []Observation) []Observation {
			other := r[1]
			other.ID = "unrelated"
			return append(r, other)
		}},
		{"changed workload", func(r []Observation) []Observation {
			for i := range r {
				r[i].Family = "coding"
			}
			return r
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			for _, e := range Evaluate(scenario.edit(matchedInvoice(500)), reference, true, nil) {
				if e.Eligible {
					t.Fatalf("invalid holdout qualified: %+v", e)
				}
			}
		})
	}
}

func TestEvidenceCostAndPairing(t *testing.T) {
	rows := matchedInvoice(4)
	rows[1].Failure = "deadline"  // correct, late
	rows[3].Failure = "incorrect" // incorrect, timely
	rows[4].Failure = "transport"
	rows[6].Failure = "transport"
	rows[7].Failure = "transport"
	e := Evaluate(rows, "reference", false, nil)[1]
	if e.Correct != 2 || e.OnTime != 2 || e.Successful != 1 || e.Both != 0 || e.OnlyCandidate != 1 || e.OnlyReference != 2 || e.Neither != 1 {
		t.Fatalf("wrong paired counts: %+v", e)
	}
	if e.PerSuccessUSD == nil || *e.PerSuccessUSD != .016 {
		t.Fatalf("failure costs omitted: %+v", e)
	}
	forward := Evaluate(rows, "reference", false, nil)
	slices.Reverse(rows)
	if reverse := Evaluate(rows, "reference", false, nil); !reflect.DeepEqual(forward, reverse) {
		t.Fatalf("unordered observations changed evaluation: %+v <> %+v", forward, reverse)
	}
	rows[1].CostUSD = nil
	for _, e := range Evaluate(rows, "reference", false, nil) {
		if e.Unknown > 0 && (e.TotalUSD != nil || e.PerSuccessUSD != nil) {
			t.Fatalf("unknown charge became known total: %+v", e)
		}
	}
}

func TestCohortStableNested(t *testing.T) {
	var counts [4]int
	for i := range 10000 {
		session := fmt.Sprint(i)
		previous := false
		for j, percent := range []int{1, 5, 25, 100} {
			selected := Cohort("profile", session, percent)
			if selected != Cohort("profile", session, percent) || previous && !selected {
				t.Fatalf("unstable cohort for %s at %d%%", session, percent)
			}
			if selected {
				counts[j]++
			}
			previous = selected
		}
	}
	if counts[0] < 60 || counts[0] > 140 || counts[1] < 400 || counts[1] > 600 || counts[2] < 2300 || counts[2] > 2700 || counts[3] != 10000 {
		t.Fatalf("unexpected stable cohort shares: %v", counts)
	}
	if Cohort("profile", "", 100) || Cohort("", "session", 100) || Cohort("profile", "session", 101) || Cohort("profile", "session", 0) {
		t.Fatal("invalid rollout inputs admitted")
	}
}
