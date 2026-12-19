package command

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"llmr.local/internal/study"
)

func TestStudyPlanAssignments(t *testing.T) {
	plan, err := study.Plan(8, 0, "Other Tool", "both")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := study.Plan(8, 0, "Other Tool", "both")
	if !reflect.DeepEqual(plan, again) {
		t.Fatal("same seed produced different study")
	}
	otherSeed, _ := study.Plan(8, 1, "Other Tool", "both")
	if reflect.DeepEqual(plan, otherSeed) {
		t.Fatal("different seed produced the same plan")
	}
	counts := map[string]int{}
	ids := map[string]bool{}
	for _, p := range plan.Participants {
		if ids[p.ID] || len(p.ID) != 32 {
			t.Fatal("invalid anonymous ID")
		}
		ids[p.ID] = true
		first, second := p.Visits[0], p.Visits[1]
		if first.Role != "first_time" || second.Role != "repeat" || first.Tool == second.Tool || !reflect.DeepEqual(first.TaskOrder, second.TaskOrder) {
			t.Fatalf("wrong visit design: %+v", p)
		}
		counts[p.Surface+first.Tool]++
	}
	for _, surface := range []string{"windows", "headless"} {
		for _, tool := range []string{"LLMR", "Other Tool"} {
			if counts[surface+tool] != 2 {
				t.Fatalf("unbalanced %s %s: %v", surface, tool, counts)
			}
		}
	}
	for _, invalid := range []struct {
		count            int
		compare, surface string
	}{
		{6, "Other", "both"}, {3, "Other", "windows"}, {202, "Other", "headless"},
		{8, "llmr", "both"}, {8, "https://example.org/", "both"}, {8, "Other", "linux"},
	} {
		if _, err := study.Plan(invalid.count, 0, invalid.compare, invalid.surface); err == nil {
			t.Fatalf("accepted invalid study: %+v", invalid)
		}
	}
}

func studyPtr[T any](v T) *T { return &v }

func studyCompletedObservation(undo float64) study.Observation {
	return study.Observation{
		Status: studyPtr("completed"), SetupVerified: studyPtr(true), ConnectSeconds: studyPtr(0.0),
		ExplainDestinationSecs: studyPtr(undo / 4), PrivateEndpointSeconds: studyPtr(undo / 2),
		OutageRecoverySeconds: studyPtr(undo * 0.75), UndoSeconds: studyPtr(undo),
		AssistanceTask: studyPtr("none"), WrongDestination: studyPtr(false), IncorrectRestore: studyPtr(false),
	}
}

func TestStudySummaryCoverage(t *testing.T) {
	plan, err := study.Plan(4, 0, "Other", "windows")
	if err != nil {
		t.Fatal(err)
	}
	var firstLLMR []*study.Visit
	for i := range plan.Participants {
		for j := range plan.Participants[i].Visits {
			v := &plan.Participants[i].Visits[j]
			seconds := 400.0
			if v.Tool == "LLMR" {
				seconds = 300
				if v.Role == "first_time" {
					firstLLMR = append(firstLLMR, v)
				}
			}
			v.Observation = studyCompletedObservation(seconds)
		}
	}
	full := study.Summarize(plan)
	if full.RecordedVisits != 8 || len(full.Groups) != 4 || len(full.Comparisons) != 2 {
		t.Fatalf("unexpected summary design %+v", full)
	}
	if got := full.Comparisons[0]; got.MedianSavingPercent == nil || *got.MedianSavingPercent != 25 || !*got.Target25PercentObserved {
		t.Fatalf("wrong measured comparison: %+v", got)
	}
	if full.Groups[0].FirstConnectMedianSeconds == nil || *full.Groups[0].FirstConnectMedianSeconds != 0 {
		t.Fatal("zero seconds was treated as absent")
	}
	checkText := func(report study.Summary, expected ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := printStudySummary(&out, report); err != nil {
			t.Fatal(err)
		}
		for _, part := range expected {
			if !strings.Contains(out.String(), part) {
				t.Errorf("summary omitted %q", part)
			}
		}
	}
	checkText(full, "8 of 8 assigned visits", "25.0% less time", "0.0s (2)", "RECOVER", "75.0s (2)")
	firstLLMR[0].Observation = study.Observation{Status: studyPtr("abandoned"), SetupVerified: studyPtr(true)}
	firstLLMR[1].Observation.IncorrectRestore = studyPtr(true)
	report := study.Summarize(plan)
	checkText(report, "abandoned 1", "incorrect restore 1", "Comparison withheld", "Missing fields", "unobserved (0)")
	got := report.Groups[0]
	if got.Assigned != 2 || got.VerifiedComplete != 0 || got.KnownFailures != 2 || got.Abandoned != 1 || got.IncorrectRestore != 1 || got.UnaidedFiveMinute != 1 || got.UnaidedFiveMinuteRate != 0.5 || got.MissingEvidenceVisits != 1 || got.MissingFields["connect_seconds"] != 1 || got.CompleteExerciseMedianSeconds != nil {
		t.Fatalf("wrong incomplete coverage: %+v", got)
	}
	if report.Comparisons[0].MedianSavingPercent != nil || report.Comparisons[1].MedianSavingPercent == nil {
		t.Fatal("missing/incorrect first-time evidence should suppress first-time comparison only")
	}
	// A complete exercise with later assistance still qualifies for the earlier
	// unaided endpoint, but cannot be used to establish an unassisted comparison.
	firstLLMR[0].Observation = studyCompletedObservation(200)
	firstLLMR[0].Observation.AssistanceTask = studyPtr("undo")
	firstLLMR[1].Observation = studyCompletedObservation(300)
	report = study.Summarize(plan)
	checkText(report, "First assistance by task", "undo=1", "assisted 1")
	if report.Groups[0].UnaidedFiveMinute != 2 || report.Groups[0].AssistanceByTask["undo"] != 1 || *report.Groups[0].CompleteExerciseMedianSeconds != 250 || report.Comparisons[0].MedianSavingPercent != nil {
		t.Fatalf("later help miscounted: %+v", report.Groups[0])
	}
	firstLLMR[0].Observation.AssistanceTask = studyPtr("explain_destination")
	if got := study.Summarize(plan).Groups[0].UnaidedFiveMinute; got != 1 {
		t.Fatalf("early help counted as unaided: %d", got)
	}
}

func TestStudyWorksheetValidation(t *testing.T) {
	plan, err := study.Plan(2, 123, "Other", "headless")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "completed.json")
	original, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	check := func(data []byte, valid bool) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readStudyWorksheet(path); (err == nil) != valid {
			t.Fatalf("valid=%v, got %v", valid, err)
		}
	}
	check(original, true)
	check(append([]byte{0xef, 0xbb, 0xbf}, original...), true)
	check(append([]byte{0xff}, original...), false)
	for _, change := range [][2]string{
		{`"status":null`, `"status":"finished"`},
		{`"status":null`, `"status":null,"participant_name":"private"`},
		{`"status":null`, `"status":null,"status":"completed"`},
		{`"connect_seconds":null`, `"connect_seconds":-1`},
		{`"connect_seconds":null,"explain_destination_seconds":null`, `"connect_seconds":5,"explain_destination_seconds":4`},
		{`"assistance_task":null`, `"assistance_task":"freeform"`},
		{`"role":"first_time"`, `"role":"repeat"`},
		{`"task_order":["connect","explain_destination"`, `"task_order":["explain_destination","connect"`},
		{`"tool":"LLMR"`, `"tool":"Other"`},
		{`"seed":123`, `"seed":999`},
	} {
		mutated := bytes.Replace(original, []byte(change[0]), []byte(change[1]), 1)
		if bytes.Equal(mutated, original) {
			t.Fatalf("failed to apply test mutation %s", change[0])
		}
		check(mutated, false)
	}
	check(append(append([]byte(nil), original...), []byte(` {}`)...), false)
	check(bytes.Repeat([]byte{' '}, study.MaxBytes+1), false)
	plan.Participants[0].Visits = plan.Participants[0].Visits[:1]
	mutated, _ := json.Marshal(plan)
	check(mutated, false)
}

func TestStudyCLI(t *testing.T) {
	var out bytes.Buffer
	if err := runStudy([]string{"plan", "-participants", "4", "-compare", "Other", "-seed", "0"}, &out); err != nil {
		t.Fatal(err)
	}
	var plan study.Worksheet
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil || plan.Seed != 0 {
		t.Fatalf("wrong plan response: %s, %v", out.String(), err)
	}
	path := filepath.Join(t.TempDir(), "study.json")
	if err := os.WriteFile(path, out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runStudy([]string{"summary", "-file", path, "-json"}, &out); err != nil {
		t.Fatal(err)
	}
	var report study.Summary
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || len(report.Groups) != 8 || report.RecordedVisits != 0 || !strings.Contains(report.Notice, "Blank worksheet") || report.Groups[0].UnaidedFiveMinuteRate != 0 || report.Comparisons[0].MedianSavingPercent != nil {
		t.Fatalf("wrong empty report: %s, %v", out.String(), err)
	}
	out.Reset()
	if err := runStudy([]string{"summary", "-file", path}, &out); err != nil || !strings.Contains(out.String(), "unobserved (0)") || !strings.Contains(out.String(), "Comparison withheld") {
		t.Fatalf("missing text coverage: %s, %v", out.String(), err)
	}
	out.Reset()
	if err := runStudy([]string{"plan", "-h"}, &out); err != nil || !strings.Contains(out.String(), "Recruit first-time users") {
		t.Fatalf("missing study instructions: %s, %v", out.String(), err)
	}
}

func TestStudyFileOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worksheet.json")
	args := []string{"plan", "-participants", "200", "-compare", "Other", "-out", path}
	if err := runStudy(args, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	plan, err := readStudyWorksheet(path)
	if err != nil || len(plan.Participants) != 200 || plan.Seed >= 1<<53 {
		t.Fatal("bad file", err)
	}
	if err := runStudy(args, &bytes.Buffer{}); err == nil {
		t.Fatal("overwrote worksheet")
	}
	again, err := readStudyWorksheet(path)
	if err != nil || !reflect.DeepEqual(again, plan) {
		t.Fatal("study changed", err)
	}
}

func TestStudyFiveMinuteBoundary(t *testing.T) {
	plan, _ := study.Plan(2, 2026, "Other", "headless")
	for _, p := range plan.Participants {
		for i := range p.Visits {
			obs := studyCompletedObservation(500)
			obs.ExplainDestinationSecs = studyPtr(300.0)
			obs.PrivateEndpointSeconds = studyPtr(310.0)
			p.Visits[i].Observation = obs
		}
	}
	for _, g := range study.Summarize(plan).Groups {
		if g.UnaidedFiveMinute != 1 {
			t.Fatal("exactly five minutes should count")
		}
	}
	for _, p := range plan.Participants {
		p.Visits[0].Observation.ExplainDestinationSecs = studyPtr(300.001)
		p.Visits[1].Observation.WrongDestination = studyPtr(true)
	}
	r := study.Summarize(plan)
	for _, g := range r.Groups {
		if g.UnaidedFiveMinute != 0 {
			t.Fatal("late or incorrect visit counted")
		}
	}
	if r.Comparisons[1].MedianSavingPercent != nil {
		t.Fatal("incorrect routing must withhold comparison")
	}
}

func TestStudyStepTimingDoesNotBridgeMissingEvidence(t *testing.T) {
	plan, _ := study.Plan(2, 1, "Other", "windows")
	for _, p := range plan.Participants {
		for j := range p.Visits {
			ob := studyCompletedObservation(400)
			ob.PrivateEndpointSeconds = nil
			if j == 1 {
				ob.IncorrectRestore = studyPtr(true)
			}
			p.Visits[j].Observation = ob
		}
	}
	for _, g := range study.Summarize(plan).Groups {
		steps := g.StepTimes
		if len(steps) != 5 || steps[1].N != 1 || *steps[1].MedianSeconds != 100 || steps[2].N != 0 || steps[3].N != 0 {
			t.Fatalf("unexpected step times %+v", steps)
		}
		if (steps[4].N == 1) != (g.Role == "first_time") {
			t.Fatal("incorrect restore counted as observed")
		}
	}
}
