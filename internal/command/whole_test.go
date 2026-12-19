package command

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/eval"
	"llmr.local/eval/whole"
)

const wholeTestReport = `{"schema":"llmr.tasks.v1","simulated":true,"first_ms":2000,"total_ms":15000,"candidate":{"name":"Candidate","tasks":2,"correct":2,"successful":2,"on_time":2,"total_usd":0.1,"per_success_usd":0.05,"calls":5},"baseline":{"name":"Baseline","tasks":2,"correct":1,"successful":1,"on_time":2,"total_usd":0.2,"per_success_usd":0.2,"calls":6},"rows":[{"task":"task-1","family":"document","candidate":{"success":true},"baseline":{"success":true}},{"task":"task-2","family":"code","candidate":{"success":true},"baseline":{"success":false}}],"checks":[{"id":"interrupted","passed":true},{"id":"invalid-edit","passed":false}]}`

func TestWholeTasksOffline(t *testing.T) {
	var calls atomic.Int64
	var stopped atomic.Bool
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "{}" || r.Method != "POST" || r.URL.Path != "/admin/lab/tasks" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("expected authenticated local benchmark request and empty object")
		}
		response := wholeTestReport
		if stopped.Load() {
			response = strings.Replace(response, `"simulated":true`, `"simulated":true,"stopped":"canceled"`, 1)
		}
		_, _ = w.Write([]byte(response))
	})
	dir := t.TempDir()
	controlBytes, err := json.Marshal(c.control)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control.json"), controlBytes, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"lab", "-dir", dir, "tasks"}
	var out bytes.Buffer
	if err := Run(context.Background(), args, &out); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"2 paired tasks", "Zero provider calls", "Cost per success", "Both succeed 1", "Candidate only 1", "Separate recovery checks  1/2 passed", "FAIL  invalid-edit"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("summary missing %q", s)
		}
	}
	out.Reset()
	path := filepath.Join(dir, "report.json")
	if err := Run(context.Background(), append(args, "-out", path, "-json"), &out); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(saved, out.Bytes()) {
		t.Fatal("JSON should be identical in the requested file and stdout", err)
	}
	var report whole.Report
	if err := json.Unmarshal(saved, &report); err != nil || len(report.Rows) != 2 || len(report.Checks) != 2 || report.Candidate.Successful != 2 {
		t.Fatal("export missing benchmark details", err)
	}
	if err := Run(context.Background(), append(args, "-out", path), &out); err == nil || calls.Load() != 2 {
		t.Fatal("existing report path must block requests", err)
	}
	unchanged, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(unchanged, saved) {
		t.Fatal("existing report was modified", err)
	}
	stopped.Store(true)
	out.Reset()
	partialPath := filepath.Join(dir, "partial.json")
	if err := Run(context.Background(), append(args, "-out", partialPath, "-json"), &out); err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Fatal("stopped run must be reported as an error", err)
	}
	partialBytes, err := os.ReadFile(partialPath)
	if err != nil || !bytes.Equal(partialBytes, out.Bytes()) || json.Unmarshal(partialBytes, &report) != nil || report.Stopped != "canceled" {
		t.Fatal("stopped run must preserve its JSON report", err)
	}
}

func TestWholeTasksLocalPreviewAndValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LLMR_HOME", dir)
	configPath := filepath.Join(dir, "models.json")
	cfg := `{"cap_micro_usd":0,"first_ms":2000,"completion_ms":15000,"max_tokens":256,"models":[{"name":"candidate","base_url":"https://candidate.example/v1","model":"small","input_usd_per_million":0,"output_usd_per_million":0},{"name":"baseline","base_url":"https://baseline.example/v1","model":"large","input_usd_per_million":0,"output_usd_per_million":0}]}`
	if err := os.WriteFile(configPath, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"lab", "tasks", "-h"}, &out); err != nil ||
		!strings.Contains(out.String(), "-live") || !strings.Contains(out.String(), "-out") {
		t.Fatal("whole-task help should not require gateway", err)
	}
	out.Reset()
	if err := Run(context.Background(), []string{"lab", "tasks", "-config", configPath, "-json"}, &out); err != nil {
		t.Fatal("preview should not require gateway", err)
	}
	var preview eval.Preview
	if err := json.Unmarshal(out.Bytes(), &preview); err != nil || !preview.WithinCap || len(preview.Destinations) != 2 || preview.Destinations[0].Calls != 48 || preview.Destinations[1].Calls != 48 {
		t.Fatal("missing preview or call bounds", err)
	}
	for _, flags := range [][]string{
		{"-live"}, {"-config", ""}, {"-out", ""}, {"unexpected"},
		{"-config", configPath, "-out", configPath},
		{"-config", configPath, "-live", "-out", configPath},
	} {
		if err := Run(context.Background(), append([]string{"lab", "tasks"}, flags...), io.Discard); err == nil {
			t.Fatalf("invalid arguments accepted: %v", flags)
		}
	}
	unchanged, err := os.ReadFile(configPath)
	if err != nil || string(unchanged) != cfg {
		t.Fatal("existing config was changed", err)
	}
	requiresKey := strings.Replace(cfg, `"model":"small"`, `"model":"small","key_env":"LLMR_TASK_TEST_MISSING_CREDENTIAL"`, 1)
	if err := os.WriteFile(configPath, []byte(requiresKey), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LLMR_TASK_TEST_MISSING_CREDENTIAL", "")
	reserved := filepath.Join(dir, "missing-key.json")
	if err := Run(context.Background(), []string{"lab", "tasks", "-config", configPath, "-out", reserved, "-live"}, io.Discard); err == nil {
		t.Fatal("missing credential must fail before dispatch")
	}
	if _, err := os.Lstat(reserved); !os.IsNotExist(err) {
		t.Fatal("an empty export reservation should be cleaned up after a preflight error", err)
	}
	expensive := strings.ReplaceAll(cfg, `"input_usd_per_million":0`, `"input_usd_per_million":1`)
	if err := os.WriteFile(configPath, []byte(expensive), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := Run(context.Background(), []string{"lab", "tasks", "-config", configPath}, &out); err != nil ||
		!strings.Contains(out.String(), "exceeds") || !strings.Contains(out.String(), "No provider calls sent") {
		t.Fatal("over-cap preview should explain why live will be blocked", err)
	}
	if err := Run(context.Background(), []string{"lab", "tasks", "-config", configPath, "-live"}, io.Discard); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatal("over-cap live run must be blocked before dispatch", err)
	}
}
