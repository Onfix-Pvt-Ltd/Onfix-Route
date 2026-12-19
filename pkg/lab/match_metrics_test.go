package lab

import (
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

func matchTestArm(model string, correct, onTime bool, cost *float64, first, total float64) MatchArm {
	return MatchArm{Row: Row{Model: model, Correct: correct, OnTime: onTime, Success: correct && onTime, CostUSD: cost, FirstMS: first, TotalMS: total}}
}

func requireMatchNumber(t *testing.T, name string, value *float64, want float64) {
	t.Helper()
	if value == nil || *value != want {
		t.Fatalf("%s = %v, want %v", name, value, want)
	}
}

func TestMatchMetricsContingencyAndTotals(t *testing.T) {
	pairs := []MatchPair{
		{Task: "a", Group: "g1", Candidate: matchTestArm("a", true, true, num(2), 2, 3), Baseline: matchTestArm("a", true, true, num(1), 3, 5)},
		{Task: "b", Group: "g1", Candidate: matchTestArm("b", true, true, num(3), 4, 5), Baseline: matchTestArm("", false, false, num(4), 0, 55)},
		{Task: "c", Group: "g2", Candidate: matchTestArm("a", false, true, num(1), 1, 2), Baseline: matchTestArm("a", true, true, num(3), 7, 9)},
		{Task: "d", Group: "g2", Candidate: matchTestArm("b", true, false, num(4), 9, 11), Baseline: matchTestArm("a", false, true, num(2), 2, 3)},
	}
	pairs[1].Candidate.Escalated = true
	pairs[1].Candidate.DecisionMS, pairs[1].Candidate.DecisionUSD, pairs[1].Candidate.ExtraCalls = 0.5, .25, 2
	pairs[3].Candidate.DecisionMS, pairs[3].Candidate.DecisionUSD, pairs[3].Candidate.ExtraCalls = 3, .5, 1
	pairs[1].Baseline.DecisionMS, pairs[1].Baseline.DecisionUSD, pairs[1].Baseline.ExtraCalls = 55, 4, 1
	before := slices.Clone(pairs)
	m := matchMetrics("invoice", pairs)
	if m.Family != "invoice" || m.Tasks != 4 || m.Groups != 2 || m.Both != 1 || m.CandidateOnly != 1 || m.BaselineOnly != 1 || m.Neither != 1 || m.Changed != 2 || m.AccuracyDelta != .25 {
		t.Fatalf("unexpected paired counts: %+v", m)
	}
	c, b := m.Candidate, m.Baseline
	if c.Correct != 3 || c.OnTime != 3 || c.Successful != 2 || c.ModelCalls != 5 || c.ExtraCalls != 3 || c.DecisionMS != 3.5 || c.DecisionUSD != .75 {
		t.Fatalf("unexpected candidate totals: %+v", c)
	}
	if b.Correct != 2 || b.OnTime != 3 || b.Successful != 2 || b.ModelCalls != 3 || b.ExtraCalls != 1 || b.DecisionMS != 55 || b.DecisionUSD != 4 {
		t.Fatalf("unexpected baseline totals: %+v", b)
	}
	requireMatchNumber(t, "candidate bill", c.TotalUSD, 10)
	requireMatchNumber(t, "baseline bill", b.TotalUSD, 10)
	requireMatchNumber(t, "candidate cost per success", c.PerSuccessUSD, 5)
	requireMatchNumber(t, "baseline cost per success", b.PerSuccessUSD, 5)
	requireMatchNumber(t, "candidate first p95", c.P95FirstMS, 9)
	requireMatchNumber(t, "candidate total p95", c.P95TotalMS, 11)
	requireMatchNumber(t, "baseline first p95", b.P95FirstMS, 7)
	requireMatchNumber(t, "baseline total p95", b.P95TotalMS, 55)
	requireMatchNumber(t, "savings", m.Savings, 0)
	if m.AccuracyLow != nil || m.AccuracyHigh != nil || m.SavingsLow != nil || m.SavingsHigh != nil {
		t.Fatal("reported intervals with fewer than ten groups")
	}
	if !reflect.DeepEqual(before, pairs) {
		t.Fatal("mutated input")
	}
}

func TestMatchMetricsUnknownAndZero(t *testing.T) {
	p := MatchPair{Task: "a", Group: "g", Candidate: matchTestArm("c", true, true, num(0), 1, 2), Baseline: matchTestArm("b", true, true, num(1), 1, 2)}
	m := matchMetrics("all", []MatchPair{p})
	requireMatchNumber(t, "zero cost per success", m.Candidate.PerSuccessUSD, 0)
	requireMatchNumber(t, "savings against positive baseline", m.Savings, 1)
	p.Candidate.CostUSD = nil
	m = matchMetrics("all", []MatchPair{p})
	if m.Candidate.TotalUSD != nil || m.Candidate.PerSuccessUSD != nil || m.Savings != nil || m.Candidate.Successful != 1 {
		t.Fatalf("unexpected metrics with unknown candidate charge: %+v", m)
	}
	p.Candidate = matchTestArm("c", false, true, num(2), 1, 2)
	m = matchMetrics("all", []MatchPair{p})
	requireMatchNumber(t, "failed task bill", m.Candidate.TotalUSD, 2)
	if m.Candidate.PerSuccessUSD != nil || m.Savings != nil {
		t.Fatal("reported cost per success or savings without candidate successes")
	}
	p.Candidate = matchTestArm("c", true, true, num(2), 1, 2)
	p.Baseline.CostUSD = num(0)
	m = matchMetrics("all", []MatchPair{p})
	requireMatchNumber(t, "known zero baseline", m.Baseline.PerSuccessUSD, 0)
	if m.Savings != nil {
		t.Fatal("reported relative savings against a zero baseline")
	}
	if got := matchTotals(nil); got.PerSuccessUSD != nil || got.P95FirstMS != nil || got.P95TotalMS != nil {
		t.Fatalf("empty totals: %+v", got)
	}
}

func TestMatchMetricsWholeGroupIntervals(t *testing.T) {
	var pairs []MatchPair
	for i := range 10 {
		group := fmt.Sprintf("group-%02d", i)
		for j := range 2 {
			pairs = append(pairs, MatchPair{
				Task: fmt.Sprintf("%s-%d", group, j), Group: group,
				Candidate: matchTestArm("a", true, true, num(1), 1, 1),
				Baseline:  matchTestArm("b", j == 0, true, num(1), 1, 1),
			})
		}
	}
	m := matchMetrics("all", pairs)
	// Each sampled group contains the same pair of outcomes. Sampling
	// individual tasks would create artificial variation in both intervals.
	requireMatchNumber(t, "accuracy delta", num(m.AccuracyDelta), .5)
	requireMatchNumber(t, "accuracy lower", m.AccuracyLow, .5)
	requireMatchNumber(t, "accuracy upper", m.AccuracyHigh, .5)
	requireMatchNumber(t, "savings", m.Savings, .5)
	requireMatchNumber(t, "savings lower", m.SavingsLow, .5)
	requireMatchNumber(t, "savings upper", m.SavingsHigh, .5)
	pairs[0].Baseline.CostUSD = nil
	unknown := matchMetrics("all", pairs)
	if unknown.Savings != nil || unknown.SavingsLow != nil || unknown.SavingsHigh != nil {
		t.Fatal("reported savings interval with unknown charge")
	}
	requireMatchNumber(t, "accuracy lower with unknown charges", unknown.AccuracyLow, .5)

	// Only one group now has a successful task on either side. Too many
	// resamples have a zero-success denominator, despite defined point savings.
	for i := 2; i < len(pairs); i++ {
		pairs[i].Candidate.Correct, pairs[i].Candidate.Success = false, false
		pairs[i].Baseline.Correct, pairs[i].Baseline.Success = false, false
	}
	pairs[0].Baseline.CostUSD = num(1)
	rare := matchMetrics("all", pairs)
	if rare.Savings == nil || rare.SavingsLow != nil || rare.SavingsHigh != nil || rare.AccuracyLow == nil || rare.AccuracyHigh == nil || *rare.AccuracyHigh <= *rare.AccuracyLow {
		t.Fatalf("unexpected intervals for sparse successes: %+v", rare)
	}
	if again := matchMetrics("all", pairs); !reflect.DeepEqual(rare, again) {
		t.Fatal("group resampling is nondeterministic")
	}
}

func TestMatchBudgetSharedOrderStopsAtUnaffordableTicket(t *testing.T) {
	pairs := make([]MatchPair, 4)
	order := []int{0, 1, 2, 3}
	rand.New(rand.NewPCG(411, 71)).Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
	for i, index := range order {
		pairs[index] = MatchPair{
			Task: fmt.Sprint(index), Candidate: matchTestArm("a", i != 0, true, num(1), 1, 1),
			Baseline: matchTestArm("b", i != 0, true, num(1), 1, 1),
		}
	}
	pairs[order[1]].Candidate.CostUSD = num(3)
	pairs[order[2]].Candidate.CostUSD = num(0)
	before := slices.Clone(pairs)
	got := matchBudget(pairs, 2)
	want := &MatchBudget{LimitUSD: 2, Candidate: MatchSpend{Attempted: 1, SpentUSD: 1}, Baseline: MatchSpend{Attempted: 2, Correct: 1, Successful: 1, SpentUSD: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("budget replay = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(before, pairs) {
		t.Fatal("mutated input")
	}
	slices.Reverse(pairs)
	if reversed := matchBudget(pairs, 2); !reflect.DeepEqual(reversed, want) {
		t.Fatalf("budget depends on input task order: %+v", reversed)
	}
	pairs[0].Baseline.CostUSD = nil
	if matchBudget(pairs, 0) != nil {
		t.Fatal("budget reported with unknown charge")
	}
}

func TestMatchBudgetPreciseCosts(t *testing.T) {
	pairs := []MatchPair{
		{Task: "a", Candidate: matchTestArm("a", true, true, num(.1), 1, 1), Baseline: matchTestArm("b", true, true, num(0), 1, 1)},
		{Task: "b", Candidate: matchTestArm("a", true, true, num(.2), 1, 1), Baseline: matchTestArm("b", true, true, num(0), 1, 1)},
	}
	if got := matchBudget(pairs, .3); got == nil || got.Candidate.Attempted != 2 || got.Candidate.SpentUSD != .3 {
		t.Fatalf("exact decimal cap rejected: %+v", got)
	}
	if got := matchBudget(pairs, math.Nextafter(.3, 0)); got == nil || got.Candidate.Attempted != 1 {
		t.Fatalf("strict decimal cap exceeded: %+v", got)
	}
	if got := matchBudget(pairs, 0); got == nil || got.Candidate.Attempted != 0 || got.Baseline.Successful != 2 || got.Baseline.SpentUSD != 0 {
		t.Fatalf("zero cap replay: %+v", got)
	}
	pairs = pairs[:1]
	pairs[0].Candidate.CostUSD = num(1e-15)
	if got := matchBudget(pairs, 5e-16); got == nil || got.Candidate.Attempted != 0 {
		t.Fatalf("tiny costs ignored: %+v", got)
	}
	pairs[0].Candidate.CostUSD = num(math.SmallestNonzeroFloat64)
	if got := matchBudget(pairs, 0); got == nil || got.Candidate.Attempted != 0 {
		t.Fatalf("smallest nonzero cost was treated as free: %+v", got)
	}
	if got := matchBudget(pairs, math.SmallestNonzeroFloat64); got == nil || got.Candidate.Successful != 1 || got.Candidate.SpentUSD != math.SmallestNonzeroFloat64 {
		t.Fatalf("smallest nonzero charge at exact cap: %+v", got)
	}
}
