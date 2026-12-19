package gateway

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"

	"llmr.local/eval/whole"
	"llmr.local/internal/study"
	"llmr.local/pkg/lab"
)

const scorePath = "/admin/lab/scorecard"

func getCheck(t *testing.T, r ScorecardReport, key string) ScorecardCheck {
	t.Helper()
	for _, c := range r.Checks {
		if c.Key == key {
			return c
		}
	}
	t.Fatalf("missing %s", key)
	return ScorecardCheck{}
}

func TestScorecardOfflineBoundary(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	before := f.state()
	in := ScorecardInput{Scenario: lab.Scenario{ID: "sample"}}
	for _, key := range []string{"", f.store.key} {
		f.send(scorePath, key, in, 401)
	}
	f.lab.replay.Lock()
	f.send(scorePath, f.admin, in, 429)
	f.lab.replay.Unlock()
	raw := f.send(scorePath, f.admin, in, 200)
	r := comparisonDecode[ScorecardReport](t, raw)
	if r.Schema != scorecardSchema || !r.Source.Illustrative || r.Assigned != 300 || len(r.Checks) != 11 || r.Latency != nil || r.Study != nil || r.Whole != nil || r.BudgetUSD != nil || len(r.Comparisons) != 2 {
		t.Fatal("bad default scope")
	}
	if r.Comparisons[0].Overall.Candidate.Successful != 299 || r.Comparisons[0].Overall.Baseline.Successful != 295 || r.Comparisons[0].Overall.Groups != 150 || r.Comparisons[1].Key != "fixed" {
		t.Fatal("unexpected sample")
	}
	for k, status := range map[string]string{"accuracy": scoreInconclusive, "reference_cost": scoreObserved, "deadlines": scoreObserved, "safety": scoreMissing, "latency": scoreMissing, "competitor_cost": scoreMissing, "equal_budget": scoreMissing, "whole": scoreMissing, "setup": scoreMissing} {
		if got := getCheck(t, r, k); got.Status != status {
			t.Fatalf("unexpected %s %s", k, got.Status)
		}
	}
	for _, secret := range []string{f.admin, f.store.key, "127.0.0.1", "decision_ms_private", `"rows"`, `"decisions"`, `"observation"`, `"router_json"`} {
		if strings.Contains(raw, secret) {
			t.Fatal("private data or unnecessary rows in export")
		}
	}
	if raw != f.send(scorePath, f.admin, in, 200) {
		t.Fatal("unstable replay")
	}
	for _, change := range []object{
		{"candidate": "import"}, {"preset": "custom"}, {"budget_usd": -1}, {"incidents": []string{"unknown"}}, {"incidents": []string{"cap", "cap"}},
		{"endpoint": "https://forbidden.invalid"}, {"latency": object{"valid": true}}, {"study_json": "{\"schema\":\"llmr.practice.v1\"}"}, {"router_json": "private-secret"}, {"whole_json": "{}"}, {"whole_json": strings.Repeat("x", (512<<10)+1)},
	} {
		change["scenario"] = in.Scenario
		if strings.Contains(f.send(scorePath, f.admin, change, 400), "private-secret") {
			t.Fatal("reflected input")
		}
	}
	if !reflect.DeepEqual(before, f.state()) || u.dispatch.Load() != 0 || u.probes.Load() != 1 {
		t.Fatal("analysis affected serving state")
	}
}

func TestScorecardCappedCompetitorAndCoverage(t *testing.T) {
	src, data := lab.ExampleSource(), lab.Example()
	scenario := lab.Scenario{ID: src.ID}
	file, err := lab.MatchTemplate(src, scenario, data)
	if err != nil {
		t.Fatal(err)
	}
	cost, extra, limit := 0.0, 0, 1.0
	file.Router, file.Version = "Other", "1.0"
	for i := range file.Decisions {
		d := &file.Decisions[i]
		d.Status, d.Model = "routed", file.Models[0]
		d.DecisionUSD, d.DecisionMS, d.ExtraCalls = &cost, &cost, &extra
	}
	run := func() ScorecardReport {
		t.Helper()
		b, _ := json.Marshal(file)
		r, err := buildScorecard(t.Context(), src, data, ScorecardInput{Scenario: scenario, RouterJSON: string(b), BudgetUSD: &limit})
		if err != nil {
			t.Fatal(err)
		}
		r.assess()
		return r
	}
	r := run()
	b := r.Comparisons[2].Budget
	if b == nil || b.Candidate.Successful != 199 || b.Baseline.Successful != 93 || b.Candidate.Correct != 199 || b.Candidate.SpentUSD > limit || getCheck(t, r, "equal_budget").Status != scoreObserved {
		t.Fatalf("wrong shared cap %+v", b)
	}
	file.Decisions[0].Status, file.Decisions[0].Model = "unsupported", ""
	file.Decisions[1].Status, file.Decisions[1].Model = "failed", ""
	r = run()
	c := r.Comparisons[2]
	if c.Unsupported != 1 || c.Failed != 1 || c.Overall.Tasks != 299 || c.Overall.Baseline.ModelCalls != 298 || r.Assigned != 300 || getCheck(t, r, "equal_budget").Status != scoreInconclusive || getCheck(t, r, "competitor_cost").Status != scoreInconclusive {
		t.Fatal("coverage gap lost")
	}
	limit = 0
	r = run()
	if r.Comparisons[0].Budget.Candidate.Attempted != 0 || r.BudgetUSD == nil {
		t.Fatal("zero cap lost")
	}
}

func TestScorecardEvidenceAndBlocks(t *testing.T) {
	data, err := os.ReadFile("../../bench/results/windows-whole-tasks.json")
	if err != nil {
		t.Fatal(err)
	}
	var tasks whole.Report
	if err := json.Unmarshal(data, &tasks); err != nil {
		t.Fatal(err)
	}
	tasks.Candidate.Successful = 999
	tasks.Finding = "private-note"
	sheet, err := study.Plan(8, 1, "Other", "both")
	if err != nil {
		t.Fatal(err)
	}
	var first *study.Observation
	for _, p := range sheet.Participants {
		for i := range p.Visits {
			v := &p.Visits[i]
			status, none := "completed", "none"
			yes, no := true, false
			connect, explain, add, recover, undo := 60., 90., 120., 200., 400.
			if v.Tool == "LLMR" {
				undo = 300
			}
			v.Observation = study.Observation{Status: &status, AssistanceTask: &none, SetupVerified: &yes, WrongDestination: &no, IncorrectRestore: &no, ConnectSeconds: &connect, ExplainDestinationSecs: &explain, PrivateEndpointSeconds: &add, OutageRecoverySeconds: &recover, UndoSeconds: &undo}
			if v.Tool == "LLMR" && i == 0 {
				first = &v.Observation
			}
		}
	}
	run := func(incidents ...string) ScorecardReport {
		t.Helper()
		taskRaw, _ := json.Marshal(tasks)
		studyRaw, _ := json.Marshal(sheet)
		in := ScorecardInput{Scenario: lab.Scenario{ID: "sample"}, Incidents: incidents, WholeJSON: string(taskRaw), StudyJSON: string(studyRaw)}
		r, err := buildScorecard(t.Context(), lab.ExampleSource(), lab.Example(), in)
		if err != nil {
			t.Fatal(err)
		}
		r.assess()
		raw, _ := json.Marshal(r)
		if strings.Contains(string(raw), "private-note") || strings.Contains(string(raw), sheet.Participants[0].ID) {
			t.Fatal("imported text or participant identifier exported")
		}
		return r
	}
	r := run()
	if r.Whole.Candidate.Successful != 22 || r.Whole.Passed != 3 || r.Study.Recorded != 16 || getCheck(t, r, "setup").Status != scoreObserved || getCheck(t, r, "usability").Status != scoreObserved || getCheck(t, r, "safety").Status != scoreMissing {
		t.Fatal("verified totals or evidence classification")
	}
	// A 180s and a 60s first connection give a 120s median. The target
	// requires strictly less than two minutes on both surfaces.
	*first.ConnectSeconds = 180
	*first.ExplainDestinationSecs = 180
	*first.PrivateEndpointSeconds = 180
	if getCheck(t, run(), "setup").Status != scoreMissed {
		t.Fatal("two-minute boundary incorrectly included")
	}
	*first.IncorrectRestore = true
	r = run()
	if r.Verdict != "Stop and investigate" || getCheck(t, r, "safety").Status != scoreBlocked {
		t.Fatal("incorrect restore did not block")
	}
	*first.IncorrectRestore = false
	for k := range incidentNames {
		if run(k).Verdict != "Stop and investigate" {
			t.Fatal("ignored incident", k)
		}
	}
	tasks.Checks[0].Result.Status = "incorrect"
	if blocked := run(); blocked.Verdict != "Stop and investigate" || blocked.Whole.Passed != 2 {
		t.Fatal("trusted supplied control result")
	}
}

func TestScorecardBoundAndMissingCosts(t *testing.T) {
	m := lab.MatchReport{Overall: lab.MatchMetrics{Family: "all", Tasks: 400, AccuracyDelta: .15}}
	for i := range 400 {
		m.Rows = append(m.Rows, lab.MatchPair{Group: string(rune(i))})
	}
	base := accuracyScreen(m, 1)[0].Lower
	adjusted := accuracyScreen(m, 10)[0].Lower
	for i := range m.Rows {
		m.Rows[i].Group = string(rune(i / 2))
	}
	grouped := accuracyScreen(m, 10)[0].Lower
	if math.Abs(base-(.15-math.Sqrt(2*math.Log(20)/400))) > 1e-12 || grouped >= adjusted || adjusted >= base {
		t.Fatal("group or simultaneous coverage penalty missing")
	}
	r := ScorecardReport{Comparisons: []ScorecardComparison{{Overall: lab.MatchMetrics{Candidate: lab.MatchSide{Successful: 1}, Baseline: lab.MatchSide{Successful: 1}}}}}
	if r.savings(0).Status != scoreMissing {
		t.Fatal("inferred missing prices")
	}
	r.Comparisons[0].Overall.Candidate.Successful = 0
	if r.savings(0).Status != scoreMissed {
		t.Fatal("zero success should fail")
	}
	d := 5.0
	r.Latency = &LatencyReport{Valid: true, Preset: "standard", DeltaP95MS: &d}
	if r.speed().Status != scoreObserved {
		t.Fatal("5 ms must be included")
	}
	d = 5.001
	if r.speed().Status != scoreMissed {
		t.Fatal("overhead failed to trip")
	}
	r.Latency.Preset = "quick"
	if r.speed().Status != scoreInconclusive {
		t.Fatal("quick result treated as proof")
	}
	r.Latency.Valid = false
	if r.speed().Status != scoreMissed {
		t.Fatal("invalid run was accepted")
	}
}
