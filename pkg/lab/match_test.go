package lab

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func worksheet(t *testing.T, src Source, s Scenario, data []Case) MatchFile {
	t.Helper()
	f, err := MatchTemplate(src, s, data)
	if err != nil {
		t.Fatal(err)
	}
	f.Router, f.Version = "Local policy", "v1"
	zero := 0
	for i := range f.Decisions {
		d := &f.Decisions[i]
		d.Status, d.Model = "routed", f.Models[i%len(f.Models)]
		d.DecisionMS, d.DecisionUSD, d.ExtraCalls = num(0), num(0), &zero
	}
	return f
}

func fileString(t *testing.T, f MatchFile) string {
	t.Helper()
	b, e := json.Marshal(f)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}

func TestMatchMatchesLabAndKeepsOrientation(t *testing.T) {
	src, data := ExampleSource(), Example()
	s := Scenario{ID: src.ID, RouterMS: 68, RouterUSD: .000015, ExtraUSD: .0001, Volume: 5000}
	base := runLab(t, src, s, data)
	for _, policy := range base.Policies[1:escalation] {
		got, err := Match(t.Context(), src, MatchRequest{Scenario: s, Candidate: policy.Key, BudgetUSD: num(1)}, data)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Source.Illustrative || got.Assigned != 300 || len(got.Rows) != 300 || got.Overall.Groups != 150 || len(got.Families) != 3 || got.Budget == nil {
			t.Fatal("missing coverage or budget")
		}
		for i, p := range got.Rows {
			if !reflect.DeepEqual(p.Candidate.Row, policy.Rows[i]) || !reflect.DeepEqual(p.Baseline.Row, base.Policies[0].Rows[i]) {
				t.Fatalf("%s diverged at task %d", policy.Key, i)
			}
		}
		m := got.Overall
		if m.Candidate.Successful != policy.Successful || m.Baseline.Successful != base.Policies[0].Successful || m.CandidateOnly+m.Both != m.Candidate.Successful || m.BaselineOnly+m.Both != m.Baseline.Successful || got.Shuffle.Successful != m.Baseline.Successful || *got.Shuffle.TotalUSD != *m.Baseline.TotalUSD {
			t.Fatal("misaligned match or control")
		}
	}
	a, err := Match(t.Context(), src, MatchRequest{Scenario: s, Candidate: "reference", Baseline: "model:sample_small"}, data)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Match(t.Context(), src, MatchRequest{Scenario: s, Candidate: "model:sample_small"}, data)
	if err != nil || a.Overall.CandidateOnly != b.Overall.BaselineOnly || a.Overall.AccuracyDelta != -b.Overall.AccuracyDelta || !reflect.DeepEqual(a.Overall.Baseline, b.Overall.Candidate) {
		t.Fatal("arm swap changed scores", err)
	}
}

func TestMatchFindingFollowsTheQuestion(t *testing.T) {
	src, data := ExampleSource(), Example()
	req := MatchRequest{Scenario: Scenario{ID: src.ID}}
	r, err := Match(t.Context(), src, req, data)
	if err != nil || !strings.Contains(r.Finding, "299 of 300") || !strings.Contains(r.Finding, "lower cost per success") || !strings.Contains(r.Finding, "simulated") {
		t.Fatal(r.Finding, err)
	}
	req.Candidate, req.Baseline = "reference", "rules"
	r, err = Match(t.Context(), src, req, data)
	if err != nil || !strings.Contains(r.Finding, "295 of 300") || !strings.Contains(r.Finding, "higher cost per success") {
		t.Fatal(r.Finding, err)
	}
	req.BudgetUSD = num(0)
	r, err = Match(t.Context(), src, req, data)
	if err != nil || !strings.HasPrefix(r.Finding, "With $0 each") || !strings.Contains(r.Finding, "delivered 0") {
		t.Fatal(r.Finding, err)
	}
}

func TestMatchImportOverheadFailureCoverageAndOrder(t *testing.T) {
	src, data := ExampleSource(), Example()
	s := Scenario{ID: src.ID, FirstMS: 2000, TotalMS: 5000, RouterMS: 1500, RouterUSD: .01, ExtraUSD: .002, Volume: 500}
	f := worksheet(t, src, s, data)
	f.Decisions[0].Status, f.Decisions[0].Model = "unsupported", ""
	d := &f.Decisions[1]
	calls := 2
	d.Status, d.Model, d.DecisionMS, d.DecisionUSD, d.ExtraCalls = "failed", "", num(10), num(.015), &calls
	f.Decisions[2].DecisionMS, f.Decisions[2].DecisionUSD = num(2000), num(.02)
	req := MatchRequest{Scenario: s, Candidate: "rules", Baseline: "import", FileJSON: fileString(t, f), BudgetUSD: num(.7)}
	r, err := Match(t.Context(), src, req, data)
	if err != nil {
		t.Fatal(err)
	}
	if r.Assigned != 300 || len(r.Unsupported) != 1 || r.Unsupported[0] != "sample-0001" || r.Failed != 1 || len(r.Rows) != 299 || r.Overall.Tasks != 299 || r.Overall.Baseline.ModelCalls != 298 || r.Overall.Baseline.ExtraCalls != 2 || r.Overall.Baseline.DecisionMS != 2010 || r.Overall.Baseline.DecisionUSD != .035 {
		t.Fatal("failed/unsupported accounting", r.Overall)
	}
	share := *runLab(t, src, s, data).EvaluationUSD / 500
	failed, slow := r.Rows[0].Baseline, r.Rows[1].Baseline
	if failed.Model != "" || failed.Success || failed.OnTime || failed.FirstMS != 0 || failed.TotalMS != 10 || *failed.CostUSD != .015+share {
		t.Fatal(failed)
	}
	o := data[2].Results[f.Decisions[2].Model]
	if !slow.Correct || slow.Success || slow.OnTime || slow.FirstMS != 2000+o.FirstMS || slow.TotalMS != 2000+o.TotalMS || math.Abs(*slow.CostUSD-(*o.USD+.02+share+.002)) > 1e-12 {
		t.Fatal(slow)
	}
	if r.Shuffle.ModelCalls != 298 || r.Shuffle.DecisionUSD != .035 || r.Shuffle.ExtraCalls != 2 || r.Budget == nil || r.Budget.Baseline.SpentUSD > .7 {
		t.Fatal("invalid shuffle or budget")
	}
	slices.Reverse(f.Decisions)
	slices.Reverse(data)
	req.FileJSON = fileString(t, f)
	again, e := Match(t.Context(), src, req, data)
	if e != nil || !reflect.DeepEqual(r, again) {
		t.Fatal("changing input order changed results", e)
	}
}

func TestMatchRejectsInvalidChoicesAndSourceDrift(t *testing.T) {
	src, data := ExampleSource(), Example()
	src.Tasks = 12
	data = data[:12]
	s := Scenario{ID: src.ID}
	f := worksheet(t, src, s, data)
	valid := fileString(t, f)
	reject := func(raw string) {
		t.Helper()
		_, e := Match(t.Context(), src, MatchRequest{Scenario: s, Baseline: "import", FileJSON: raw}, data)
		if e == nil || strings.Contains(e.Error(), "private-secret") {
			t.Fatal("accepted invalid import or echoed input", e)
		}
	}
	for _, bad := range []string{"", valid + "{}", strings.Repeat(" ", 1<<20) + valid, strings.Replace(valid, `"router":`, `"router":"private-secret","router":`, 1),
		strings.Replace(valid, `"task":`, `"prompt":"private-secret","task":`, 1),
		strings.Replace(valid, `"model":`, `"model":"private-secret","model":`, 1),
		strings.Replace(valid, `"extra_calls":0`, `"extra_calls":null`, 1),
		strings.Replace(valid, `"decision_ms":0`, `"decision_ms":-3`, 1),
		strings.Replace(valid, `"decision_usd":0`, `"decision_usd":1e999`, 1),
		strings.Replace(valid, `"extra_calls":0`, `"extra_calls":0.5`, 1),
		strings.Replace(valid, `"status":"routed"`, `"status":"unsupported"`, 1),
		strings.Replace(valid, `"sample-0001"`, `"sample-0002"`, 1),
		strings.Replace(valid, `"family":"invoice"`, `"family":"code"`, 1),
		strings.Replace(valid, `"sample_ref"`, `"unknown"`, 1),
		strings.Replace(valid, `"mode":"default"`, `"mode":"private-secret"`, 1),
		strings.Replace(valid, `"version":"v1"`, `"version":"private-secret\n"`, 1),
	} {
		reject(bad)
	}
	for i := range f.Decisions {
		f.Decisions[i].Model = ""
		f.Decisions[i].Status = "unsupported"
	}
	reject(fileString(t, f))
	s.TotalMS = 10000
	reject(valid)
	s.TotalMS = 0
	data[0].Results["sample_ref"] = Outcome{}
	reject(valid)
	for _, req := range []MatchRequest{{Candidate: "reference"}, {Baseline: "model:sample_ref", Candidate: "reference"}, {Baseline: "escalation"}, {Candidate: "import"}, {BudgetUSD: num(-1)}, {BudgetUSD: num(math.NaN())}, {FileJSON: valid}, {Baseline: "model:unknown"}} {
		req.Scenario = s
		if _, err := Match(t.Context(), src, req, data); err == nil {
			t.Fatal("accepted invalid options")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Match(ctx, src, MatchRequest{Scenario: s}, data); err != context.Canceled {
		t.Fatal("cancel ignored")
	}
	src.Suite = "holdout"
	if _, err := MatchTemplate(src, s, data); err == nil {
		t.Fatal("holdout was exposed")
	}
}

func TestMatchUnknownPriceCannotBuySuccess(t *testing.T) {
	src, data := ExampleSource(), Example()
	o := data[0].Results["sample_small"]
	o.USD = nil
	data[0].Results["sample_small"] = o
	req := MatchRequest{Scenario: Scenario{ID: src.ID}, Candidate: "model:sample_small", BudgetUSD: num(50)}
	r, err := Match(t.Context(), src, req, data)
	if err != nil || r.Overall.Savings != nil || r.Overall.SavingsLow != nil || r.Budget != nil || r.Overall.Candidate.TotalUSD != nil || r.Overall.AccuracyLow == nil {
		t.Fatal("unknown usage was treated as free", err)
	}
}
