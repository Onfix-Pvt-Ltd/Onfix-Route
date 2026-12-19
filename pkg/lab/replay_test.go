package lab

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func runLab(t *testing.T, source Source, scenario Scenario, rows []Case) Report {
	t.Helper()
	r, err := Replay(t.Context(), source, scenario, rows)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestOfflineReplayCannotLearnFromHeldOutOutcomes(t *testing.T) {
	src, rows := ExampleSource(), Example()
	s := Scenario{ID: src.ID}
	original := runLab(t, src, s, rows)
	if original.Calibration.Predictions != 900 || original.Calibration.Brier == nil || *original.Calibration.Brier >= .2 || len(original.ByFamily) != 3 {
		t.Fatal(original.Calibration)
	}
	if original.Policies[learner].Changed == 0 || original.Policies[escalation].FalseAccepts == 0 || original.Policies[escalation].Escalations == 0 || !strings.Contains(original.Advice, "Simulation") {
		t.Fatal("inactive simulation")
	}
	slices.Reverse(rows)
	if !reflect.DeepEqual(original, runLab(t, src, s, rows)) {
		t.Fatal("order affects deterministic replay")
	}
	slices.Reverse(rows)
	counts := map[string]int{}
	groups := map[string]int{}
	for i, c := range rows {
		v := original.Policies[learner].Rows[i]
		if groups[c.Group] != 0 && groups[c.Group] != v.Fold {
			t.Fatal("related tasks crossed the holdout boundary")
		}
		groups[c.Group] = v.Fold
		for _, k := range []int{learner, shuffle} {
			row := original.Policies[k].Rows[i]
			key := fmt.Sprint(row.Fold, row.Family, row.Model)
			if k == learner {
				counts[key]++
			} else {
				counts[key]--
			}
		}
		if v.Fold == 1 {
			for id, o := range c.Results {
				o.Correct = !o.Correct
				o.USD = num(1000)
				o.FirstMS, o.TotalMS = 8000, 9999
				o.Accepted = false
				c.Results[id] = o
			}
		}
	}
	for key, n := range counts {
		if n != 0 {
			t.Fatal("share mismatch", key)
		}
	}
	changed := runLab(t, src, s, rows)
	for k, p := range original.Policies {
		for i, a := range p.Rows {
			if a.Fold != 1 {
				continue
			}
			b := changed.Policies[k].Rows[i]
			if a.Model != b.Model || a.Abstained != b.Abstained || !reflect.DeepEqual(a.Probability, b.Probability) {
				t.Fatal("test outcomes affected selection", p.Key, a, b)
			}
		}
	}
}

func study(n int) (Source, Scenario, []Case) {
	src := Source{ID: "test", Suite: "study", Tasks: n, FirstMS: 100, TotalMS: 200, Models: []Model{{"r", "Reference"}, {"c", "Compact"}}, Families: []string{"invoice"}}
	rows := make([]Case, n)
	for i := range rows {
		id := fmt.Sprint(i)
		rows[i] = Case{Task: id, Family: "invoice", Group: id, Checks: true, Results: map[string]Outcome{
			"r": {true, true, true, 50, 140, num(.01)},
			"c": {true, true, true, 10, 30, num(.002)},
		}}
	}
	return src, Scenario{ID: src.ID}, rows
}

func closeTo(t *testing.T, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-10 {
		t.Fatalf("want %g, got %v", want, got)
	}
}

func TestCostsAndControls(t *testing.T) {
	src, s, rows := study(20)
	r := runLab(t, src, s, rows)
	closeTo(t, r.AvoidableUSD, .16)
	closeTo(t, r.EvaluationUSD, .24)
	closeTo(t, r.Policies[fixed].Low, .8)
	closeTo(t, r.Policies[fixed].High, .8)
	if !strings.Contains(r.Advice, "Cheapest fixed") || r.PossibleSuccesses != 20 {
		t.Fatal(r.Advice)
	}
	s.Volume = 20
	s.ExtraUSD = .003
	s.RouterUSD = .001
	s.RouterMS = 3.5
	s.CheckUSD = .0015
	s.CheckMS = 4
	r = runLab(t, src, s, rows)
	closeTo(t, r.Policies[reference].PerSuccessUSD, .013)
	closeTo(t, r.Policies[fixed].PerSuccessUSD, .017)
	closeTo(t, r.Policies[rules].PerSuccessUSD, .018)
	closeTo(t, r.Policies[escalation].PerSuccessUSD, .0195)
	closeTo(t, r.Policies[escalation].P95FirstMS, 37.5)
	if !strings.Contains(r.Advice, "Keep the reference") {
		t.Fatal(r.Advice)
	}
	// Reject even correct hidden answers if the independent check failed.
	rows[0].Results["c"] = Outcome{true, true, false, 10, 30, num(.002)}
	rows[1].Results["c"] = Outcome{false, true, true, 10, 30, num(.002)}
	rows[2].Results["c"] = Outcome{false, true, false, 10, 99, num(.002)}
	rows[3].Results["c"] = Outcome{false, true, false, 10, 60, num(.002)}
	r = runLab(t, src, s, rows)
	p := r.Policies[escalation]
	if p.FalseAccepts != 1 || p.Escalations != 2 || p.Checks != 20 || p.Attempts != 22 || p.Successful != 17 {
		t.Fatalf("bad totals %+v", p)
	}
	for _, v := range p.Rows {
		switch v.Task {
		case "0":
			if !v.Escalated || !v.Success || v.FirstMS != 87.5 || v.TotalMS != 177.5 {
				t.Fatal(v)
			}
			closeTo(t, v.CostUSD, .0325)
		case "1":
			if v.Success || !v.FalseAccept || v.Escalated {
				t.Fatal(v)
			}
		case "2":
			if v.Escalated || v.OnTime || v.FirstMS != 0 {
				t.Fatal(v)
			}
		case "3":
			if !v.Escalated || !v.Correct || v.OnTime || v.TotalMS != 207.5 {
				t.Fatal(v)
			}
		}
	}
}

func TestNoSilentSuccessOrFreeCharge(t *testing.T) {
	src, s, rows := study(10)
	rows[0].Results["r"] = Outcome{USD: nil}
	rows[0].Results["c"] = Outcome{Complete: true, Correct: true, Accepted: true, FirstMS: 80, TotalMS: 101, USD: num(.001)}
	r := runLab(t, src, s, rows)
	if r.EvaluationUSD != nil || r.AvoidableUSD != nil || r.Policies[0].TotalUSD != nil || r.Policies[0].Successful != 9 || !strings.Contains(r.Advice, "unknown") {
		t.Fatal(r.Advice)
	}
	s.Volume = 10
	r = runLab(t, src, s, rows)
	for _, p := range r.Policies {
		if p.TotalUSD != nil || p.Savings != nil || p.Low != nil {
			t.Fatal(p.Key)
		}
	}
	s.FirstMS = 1
	r = runLab(t, src, s, rows)
	for _, p := range r.Policies {
		if p.Successful > 0 || p.PerSuccessUSD != nil || p.Savings != nil {
			t.Fatal(p.Key)
		}
	}
	if r.PossibleSuccesses != 0 {
		t.Fatal("hindsight revived incomplete answer")
	}
}

func TestReplayRejectsUnusableEvidence(t *testing.T) {
	src, s, rows := study(8)
	r := runLab(t, src, s, rows)
	if r.Policies[fixed].Low != nil {
		t.Fatal("interval on tiny sample")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Replay(canceled, src, s, rows); err == nil {
		t.Fatal("ignored cancellation")
	}
	for _, mutate := range []func(){
		func() { src.Suite = "holdout" }, func() { src.Blocked = "closed" }, func() { s.RouterMS = math.NaN() },
		func() { rows[0].Task = rows[1].Task }, func() { delete(rows[0].Results, "c") },
		func() { rows[0].Results["c"] = Outcome{USD: num(-1)} }, func() { rows[0].Results["r"] = Outcome{FirstMS: 100, TotalMS: 1} },
		func() { rows[0].X[0] = math.Inf(1) }, func() {
			for i := range rows {
				rows[i].Group = "shared"
			}
		},
	} {
		src, s, rows = study(8)
		mutate()
		if _, err := Replay(t.Context(), src, s, rows); err == nil {
			t.Fatal("accepted invalid matrix")
		}
	}
}

func TestIrrelevantExpensiveAlternative(t *testing.T) {
	src, s, rows := study(100)
	before := runLab(t, src, s, rows)
	src.Models = append(src.Models, Model{"more", "Expensive"})
	for i := range rows {
		rows[i].Results["more"] = Outcome{true, true, true, 1, 5, num(1)}
	}
	after := runLab(t, src, s, rows)
	if !reflect.DeepEqual(before.Policies, after.Policies) {
		t.Fatal("dominated arm changed assignments")
	}
	s.Omit = []string{"more"}
	omit := runLab(t, src, s, rows)
	if !reflect.DeepEqual(omit.Policies, before.Policies) || *omit.EvaluationUSD != *after.EvaluationUSD {
		t.Fatal("counterfactual changed historical bill")
	}
}
