package command

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llmr.local/internal/gateway"
)

func TestLabScorecardRequests(t *testing.T) {
	requests := make(chan gateway.ScorecardInput, 2)
	response := `{"schema":"llmr.scorecard.v1","source":{"id":"sample","illustrative":true},"candidate_label":"Rules","assigned":12,"summary":"Review additional evidence.","verdict":"incomplete","checks":[{"status":"missing","title":"Local speed","value":"unavailable","target":"< 20 ms","next":"Measure latency"}],"comparisons":[{"label":"Reference","overall":{"tasks":12,"groups":4,"candidate":{"successful":9},"baseline":{"successful":8}}}]}`
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/admin/lab/scorecard" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("expected an authenticated scorecard POST")
		}
		var req gateway.ScorecardInput
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		requests <- req
		_, _ = w.Write([]byte(response))
	})
	var out bytes.Buffer
	if err := c.lab([]string{"scorecard"}, &out); err != nil {
		t.Fatal(err)
	}
	req := <-requests
	if req.Candidate != "rules" || req.Scenario.ID != "sample" || req.BudgetUSD != nil || req.Preset != "" {
		t.Errorf("unexpected defaults %+v", req)
	}
	for _, value := range []string{"Simulated example", "incomplete", "missing", "Measure latency", "Reference", "9 / 8", "20 ms"} {
		if !strings.Contains(out.String(), value) {
			t.Errorf("human report missing %q", value)
		}
	}
	dir := t.TempDir()
	router := filepath.Join(dir, "router.json")
	tasks := filepath.Join(dir, "tasks.json")
	study := filepath.Join(dir, "study.json")
	for _, path := range []string{router, tasks, study} {
		if err := os.WriteFile(path, []byte("\xef\xbb\xbf{ \"schema\": \"example\" }"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	export := filepath.Join(dir, "report.json")
	out.Reset()
	err := c.lab([]string{"scorecard", "-candidate", "learned", "-id", "run", "-family", "invoice", "-budget-usd", "0",
		"-router", router, "-tasks", tasks, "-study", study, "-latency", "quick", "-incidents", "leak,cap", "-out", export, "-json"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	req = <-requests
	if req.Candidate != "learned" || req.BudgetUSD == nil || *req.BudgetUSD != 0 || req.Scenario.ID != "run" ||
		req.Scenario.Family != "invoice" || req.Preset != "quick" || len(req.Incidents) != 2 {
		t.Errorf("unexpected request %+v", req)
	}
	for _, raw := range []string{req.RouterJSON, req.WholeJSON, req.StudyJSON} {
		if raw != "{ \"schema\": \"example\" }" {
			t.Errorf("evidence was changed %q", raw)
		}
	}
	data, err := os.ReadFile(export)
	if err != nil || string(data) != out.String() {
		t.Fatalf("expected identical file and JSON stdout, got %v", err)
	}
}

func TestLabScorecardInvalidOptionsAndHelp(t *testing.T) {
	c := comparisonClient(t, func(http.ResponseWriter, *http.Request) {
		t.Error("invalid options should be rejected before requesting the scorecard")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, make([]byte, (512<<10)+1), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-candidate", "reference"}, {"-budget-usd", "NaN"}, {"-latency", "automatic"},
		{"-incidents", "private notes"}, {"-tasks", big}, {"-router", dir}, {"-study", ""},
		{"-out", path}, {"-out", ""},
	} {
		var out bytes.Buffer
		if err := c.lab(append([]string{"scorecard"}, args...), &out); err == nil {
			t.Errorf("expected rejection for %v", args)
		}
	}
	if data, _ := os.ReadFile(path); string(data) != "original" {
		t.Fatal("existing report was modified")
	}
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"lab", "scorecard", "-h"}, &out); err != nil ||
		!strings.Contains(out.String(), "-latency") || !strings.Contains(out.String(), "-incidents") {
		t.Fatalf("scorecard help unavailable %v", err)
	}
}
