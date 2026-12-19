package command

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/pkg/lab"
)

const labMatchResponse = `{
	"source":{"id":"sample","suite":"sample","illustrative":true},
	"scenario":{"id":"sample","first_ms":2000,"total_ms":12000},
	"candidate_key":"rules","baseline_key":"reference","candidate_label":"Rules","baseline_label":"Reference",
	"matrix_id":"matrix1","assigned":31,"unsupported":["task-31"],"failed":1,
	"overall":{
		"family":"all","tasks":30,"groups":10,"candidate":{"correct":28,"on_time":27,"successful":25,"total_usd":2,"per_success_usd":0.08,"p95_first_ms":220,"p95_total_ms":1800,"model_calls":30},
		"baseline":{"correct":26,"on_time":29,"successful":25,"total_usd":1,"per_success_usd":0.04,"model_calls":29,"extra_calls":10,"decision_ms":200,"decision_usd":0.02},
		"both":24,"candidate_only":1,"baseline_only":1,"neither":4,"changed":6,
		"accuracy_delta":0.066666667,"accuracy_low":-0.02,"accuracy_high":0.09,
		"savings":-1,"savings_low":-1.3,"savings_high":-0.3
	},
	"families":[{"family":"invoice","tasks":3,"groups":2,"candidate":{"correct":2,"successful":2},"baseline":{"correct":3,"successful":2},"accuracy_delta":-0.3333,"savings":null}],
	"budget_usd":1.1,"budget":{"limit_usd":1.1,"candidate":{"attempted":15,"successful":14,"spent_usd":1.09},"baseline":{"attempted":30,"successful":25,"spent_usd":1}},
	"shuffle":{"successful":20,"per_success_usd":0.05},
	"finding":"Collect fresh evidence.",
	"rows":[{"task":"task-1","family":"invoice","candidate":{"model":"small","success":true},"baseline":{"model":"sample_ref","success":true}}]
}`

func TestLabMatchRequestAndOutput(t *testing.T) {
	requests := make(chan lab.MatchRequest, 2)
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/admin/lab/match" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("expected authenticated request to Lab match")
		}
		var req lab.MatchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		requests <- req
		_, _ = w.Write([]byte(labMatchResponse))
	})
	var out bytes.Buffer
	if err := c.lab([]string{"match"}, &out); err != nil {
		t.Fatal(err)
	}
	req := <-requests
	if req.Candidate != "rules" || req.Baseline != "reference" || req.BudgetUSD != nil || req.FileJSON != "" ||
		!reflect.DeepEqual(req.Scenario, lab.Scenario{ID: "sample", Omit: []string{}}) {
		t.Errorf("unexpected default request %+v", req)
	}
	for _, expected := range []string{
		"Simulated example.", "Rules", "Reference", "31 assigned", "30 paired tasks", "10 held-out groups",
		"Unsupported tasks excluded from both arms  1", "Imported routing failures included  1", "task-31",
		"Successful", "Correct", "On time", "Cost per success", "P95 first / total (ms)", "Extra routing calls",
		"Both succeed 24 | Candidate only 1 | Baseline only 1 | Neither 4",
		"+6.7 pp", "-100.0%", "-130.0% to -30.0%", "invoice", "-33.3 pp", "unavailable",
		"Shared spending cap", "15/30 attempted, 14 successful", "Shuffled baseline mix", "Collect fresh evidence.",
		"Exploratory offline comparison", "Zero provider calls", "unknown",
	} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("match output missing %q", expected)
		}
	}
	out.Reset()
	args := []string{"match", "-candidate", "model:small", "-baseline", "learned", "-budget-usd", "0",
		"-id", "run1", "-family", "invoice", "-first-ms", "100", "-total-ms", "1000",
		"-volume", "500", "-router-ms", "5", "-router-usd", ".001", "-check-ms", "2", "-check-usd", ".002",
		"-extra-usd", ".003", "-omit", "a, b", "-json"}
	if err := c.lab(args, &out); err != nil {
		t.Fatal(err)
	}
	req = <-requests
	want := lab.Scenario{ID: "run1", Family: "invoice", FirstMS: 100, TotalMS: 1000, Volume: 500,
		RouterMS: 5, RouterUSD: .001, CheckMS: 2, CheckUSD: .002, ExtraUSD: .003, Omit: []string{"a", "b"}}
	if !reflect.DeepEqual(req.Scenario, want) || req.Candidate != "model:small" || req.Baseline != "learned" || req.BudgetUSD == nil || *req.BudgetUSD != 0 {
		t.Errorf("unexpected customized request %+v", req)
	}
	var report lab.MatchReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.MatrixID != "matrix1" ||
		report.Overall.Baseline.P95TotalMS != nil || len(report.Rows) != 1 || report.Rows[0].Candidate.Model != "small" ||
		len(report.Families) != 1 || report.Families[0].Savings != nil || report.Shuffle == nil {
		t.Fatal("incomplete JSON match report", err)
	}
}

func TestLabTemplateJSON(t *testing.T) {
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		want := lab.Scenario{ID: "run1", Family: "invoice", Volume: 50, Omit: []string{"smaller"}}
		var scenario lab.Scenario
		if r.Method != "POST" || r.URL.Path != "/admin/lab/template" || r.Header.Get("Authorization") != "Bearer local-test" ||
			json.NewDecoder(r.Body).Decode(&scenario) != nil || !reflect.DeepEqual(scenario, want) {
			t.Errorf("unexpected template request %+v", scenario)
		}
		_, _ = w.Write([]byte(`{"schema":"llmr.match.v1","matrix_id":"matrix1","router":"","version":"","mode":"default","models":["sample_ref","small"],"decisions":[{"task":"task-1","family":"invoice","status":"","model":"","decision_ms":null,"decision_usd":null,"extra_calls":null}]}`))
	})
	var out bytes.Buffer
	if err := c.lab([]string{"template", "-id", "run1", "-family", "invoice", "-volume", "50", "-omit", "smaller"}, &out); err != nil {
		t.Fatal(err)
	}
	var template lab.MatchFile
	if err := json.Unmarshal(out.Bytes(), &template); err != nil || template.Schema != "llmr.match.v1" ||
		template.MatrixID != "matrix1" || template.Mode != "default" || len(template.Models) != 2 || len(template.Decisions) != 1 {
		t.Fatal("expected JSON worksheet", err)
	}
	for _, field := range []string{"decision_ms", "decision_usd", "extra_calls"} {
		if !strings.Contains(out.String(), "\""+field+"\": null") {
			t.Errorf("worksheet missing blank %s", field)
		}
	}
}

func TestLabMatchImportPreservesOriginalJSON(t *testing.T) {
	// The server must see both repeated keys and the additional unknown field.
	// The CLI must preserve the original JSON rather than parse and normalize it.
	raw := " {\r\n  \"router\" : \"one\", \"router\" : \"two\", \"unknown\": true\r\n} "
	file := filepath.Join(t.TempDir(), "choices.json")
	if err := os.WriteFile(file, append([]byte{0xef, 0xbb, 0xbf}, []byte(raw)...), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req lab.MatchRequest
		if r.URL.Path != "/admin/lab/match" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Baseline != "import" || req.FileJSON != raw {
			t.Error("original worksheet text or implicit import baseline missing")
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Worksheet contains duplicate fields. Export a new template."}}`))
	})
	for _, flags := range [][]string{
		{"match", "-file", file},
		{"match", "-baseline", "import", "-file", file},
	} {
		var out bytes.Buffer
		err := c.lab(flags, &out)
		if err == nil || !strings.Contains(err.Error(), "duplicate fields") || out.Len() != 0 {
			t.Fatal("expected sanitized server validation error", err)
		}
	}
	if calls.Load() != 2 {
		t.Fatal("expected both imports to reach server validation")
	}
}

func TestLabMatchAndTemplateRejectInvalidFlags(t *testing.T) {
	var calls atomic.Int64
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	})
	dir := t.TempDir()
	large := filepath.Join(dir, "large.json")
	invalid := filepath.Join(dir, "invalid.json")
	empty := filepath.Join(dir, "empty.json")
	for path, contents := range map[string][]byte{
		large: make([]byte, (1<<20)+1), invalid: {0xff, 0xfe, '{', 0}, empty: {0xef, 0xbb, 0xbf},
	} {
		if err := os.WriteFile(path, contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"match", "-candidate", "import"}, {"match", "-candidate", "escalation"}, {"match", "-baseline", "model:"},
		{"match", "-candidate", "reference"}, {"match", "-baseline", "rules"},
		{"match", "-file", ""}, {"match", "-baseline", "import"}, {"match", "-file", invalid, "-baseline", "fixed"},
		{"match", "-file", dir}, {"match", "-file", empty}, {"match", "-file", large}, {"match", "-file", invalid},
		{"match", "-file", filepath.Join(dir, "missing.json")},
		{"match", "-budget-usd", "NaN"}, {"match", "-budget-usd", "+Inf"}, {"match", "-budget-usd", "-1"}, {"match", "-budget-usd", "1000000001"},
		{"match", "-first-ms", "2000", "-total-ms", "1000"}, {"match", "extra"},
		{"template", "-candidate", "rules"}, {"template", "-baseline", "reference"}, {"template", "-budget-usd", "1"},
		{"template", "-file", invalid}, {"template", "-volume", "-1"},
		{"replay", "-candidate", "learned"}, {"sources", "-budget-usd", "0"},
	} {
		if err := c.lab(args, &bytes.Buffer{}); err == nil || calls.Load() != 0 {
			t.Fatalf("invalid arguments reached gateway: %v", args)
		}
	}
}
