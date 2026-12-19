package command

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/internal/gateway"
)

const outcomesResponse = `{"simulation":false,"endpoint":"/llmr/v1/outcomes","profile_version":"invoice-v1","mode":"pilot","percent":5,"expires_at":"2026-12-21T00:00:00Z","grant_id":"grant-one","evaluator_version":"grader-v1","locked":true,"target":60,"pending":5,"reviewed":12,"graded":9,"helpful":7,"unhelpful":1,"events":[{"decision_id":"dec_one","source":"grader","evaluator_version":"grader-v1","result":"correct","sampled":true,"percent":5,"at":"2026-12-18T00:00:00Z"}]}`

func outcomeControlDir(t *testing.T, c control) string {
	t.Helper()
	dir := t.TempDir()
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOutcomesStatusAndDemo(t *testing.T) {
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/admin/outcomes" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("expected authenticated outcomes read")
		}
		response := outcomesResponse
		if r.URL.Query().Get("demo") == "1" {
			response = strings.Replace(response, `"simulation":false`, `"simulation":true`, 1)
		}
		_, _ = w.Write([]byte(response))
	})
	dir := outcomeControlDir(t, c.control)
	var out bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return Run(context.Background(), append([]string{"outcomes", "-dir", dir}, args...), &out)
	}
	if err := run("status"); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"12/60", "Grader  9", "Operator  3", "Awaiting review  5", "Helpful  7", "Unhelpful  1", "locked", "dec_one", "llmr outcomes issue -version invoice-v1 -evaluator grader-v1 -replace grant-one", "llmr outcomes revoke -version invoice-v1 -grant grant-one"} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("status missing %q", expected)
		}
	}
	if err := run("demo"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Simulated example") || strings.Contains(out.String(), "llmr outcomes issue") || strings.Contains(out.String(), "llmr outcomes revoke") {
		t.Fatal("demo must be identifiable as read-only and omit write guidance")
	}
	if err := run("demo", "-json"); err != nil {
		t.Fatal(err)
	}
	var status gateway.OutcomeStatus
	if err := json.Unmarshal(out.Bytes(), &status); err != nil || !status.Simulation || status.Graded != 9 || len(status.Events) != 1 {
		t.Fatal("invalid JSON status", err)
	}
}

func TestOutcomesGrants(t *testing.T) {
	var calls atomic.Int32
	want := []map[string]string{
		{"profile_version": "invoice-v1", "grant_id": "", "evaluator_version": "grader-v1"},
		{"profile_version": "invoice-v1", "grant_id": "grant-one", "evaluator_version": "grader-v1"},
		{"profile_version": "invoice-v1", "grant_id": "grant-one"},
	}
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		call := calls.Add(1)
		var got map[string]string
		if call > 3 || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer local-test" ||
			json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, want[call-1]) {
			t.Error("unexpected grant update")
		}
		if call <= 2 && r.URL.Path == "/admin/outcomes/issue" {
			_, _ = w.Write([]byte(`{"key":"demo-grader-secret","grant_id":"issued-grant","profile_version":"invoice-v1","evaluator_version":"grader-v1"}`))
			return
		}
		if call != 3 || r.URL.Path != "/admin/outcomes/revoke" {
			t.Error("unexpected grant mutation endpoint")
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	dir := outcomeControlDir(t, c.control)
	var out bytes.Buffer
	run := func(args ...string) error {
		out.Reset()
		return Run(context.Background(), append([]string{"outcomes", "-dir", dir}, args...), &out)
	}
	for _, args := range [][]string{
		{"issue", "-evaluator", "grader-v1"},
		{"issue", "-version", "invoice-v1"},
		{"issue", "-version", "invoice-v1", "-evaluator", "invalid evaluator"},
		{"issue", "-version", "invoice-v1", "-evaluator", "grader-v1", "-replace="},
		{"revoke"},
		{"revoke", "-version", "invoice-v1"},
		{"revoke", "-grant", "grant-one"},
		{"status", "extra"},
	} {
		if err := run(args...); err == nil || calls.Load() != 0 || out.Len() != 0 {
			t.Fatalf("invalid command reached gateway: %v", args)
		}
	}
	for _, args := range [][]string{
		{"issue", "-version", "invoice-v1", "-evaluator", "grader-v1"},
		{"issue", "-version", "invoice-v1", "-evaluator", "grader-v1", "-replace", "grant-one"},
	} {
		if err := run(args...); err != nil || out.String() != "demo-grader-secret\n" {
			t.Fatal("issue must yield only the new key", err)
		}
	}
	if err := run("revoke", "-version", "invoice-v1", "-grant", "grant-one"); err != nil || !strings.Contains(out.String(), "revoked") || strings.Contains(out.String(), "demo-grader-secret") {
		t.Fatal("revoke confirmation failed", err)
	}
}

func TestOutcomesReportWithoutControlAndAuthority(t *testing.T) {
	t.Setenv("LLMR_HOME", t.TempDir())
	t.Setenv("LLMR_KEY", "test-app-secret")
	t.Setenv("LLMR_GRADER_KEY", "test-grader-secret")
	var calls atomic.Int32
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var got gateway.OutcomeRequest
		if r.Method != "POST" || r.URL.Path != "/llmr/v1/outcomes" || json.NewDecoder(r.Body).Decode(&got) != nil ||
			got.DecisionID != "dec-one" || got.TaskID != "opaque task ID" || got.EvaluatorVersion != "evaluator-v2" {
			t.Error("invalid outcome request")
		}
		switch got.Result {
		case "helpful", "unhelpful":
			if r.Header.Get("Authorization") != "Bearer test-app-secret" {
				t.Error("rating used wrong authority")
			}
			_, _ = w.Write([]byte(`{"status":"recorded","source":"rating","counted":false,"paused":false}`))
		case "correct", "incorrect":
			if r.Header.Get("Authorization") != "Bearer test-grader-secret" {
				t.Error("grade used wrong authority")
			}
			_, _ = w.Write([]byte(`{"status":"corrected","source":"grader","counted":false,"paused":true}`))
		default:
			t.Error("unexpected result")
		}
	})
	var out bytes.Buffer
	base := []string{"outcomes", "report", "-port", strconv.Itoa(c.Port)}
	valid := append(append([]string{}, base...), "-decision", "dec-one", "-task", "opaque task ID", "-evaluator", "evaluator-v2", "-result")
	for _, args := range [][]string{
		append(append([]string{}, valid...), "maybe"),
		append(append([]string{}, base...), "-decision", "dec-one", "-task", " task", "-evaluator", "evaluator-v2", "-result", "correct"),
		append(append([]string{}, base...), "-decision", "dec-one", "-task", "task\"\n", "-evaluator", "evaluator-v2", "-result", "correct"),
		append(append([]string{}, base...), "-decision", "dec-one", "-task", strings.Repeat("X", 257), "-evaluator", "evaluator-v2", "-result", "correct"),
		append(append([]string{}, base...), "-decision", "dec-one", "-evaluator", "evaluator-v2", "-result", "correct"),
		append(append([]string{}, base...), "-decision", "dec-one", "-task", "task", "-result", "helpful"),
		{"outcomes", "report", "-secret=test-grader-secret"},
	} {
		if err := Run(context.Background(), args, &out); err == nil || calls.Load() != 0 || out.Len() != 0 || strings.Contains(err.Error(), "test-grader-secret") {
			t.Fatalf("invalid report reached gateway or leaked an argument")
		}
	}
	for _, result := range []string{"helpful", "unhelpful", "correct", "incorrect"} {
		out.Reset()
		args := append(append([]string{}, valid...), result, "-json")
		if err := Run(context.Background(), args, &out); err != nil {
			t.Fatal(err)
		}
		var ack gateway.OutcomeAck
		if err := json.Unmarshal(out.Bytes(), &ack); err != nil || ack.Status == "" || strings.Contains(out.String(), "secret") || strings.Contains(out.String(), "opaque") {
			t.Fatal("invalid report acknowledgement", err)
		}
	}
	t.Setenv("LLMR_GRADER_KEY", "")
	if err := Run(context.Background(), append(valid, "correct"), &out); err == nil || calls.Load() != 4 || !strings.Contains(err.Error(), "LLMR_GRADER_KEY") {
		t.Fatal("grader must not fall back to app authority")
	}
	t.Setenv("LLMR_KEY", "")
	t.Setenv("LLMR_GRADER_KEY", "test-grader-secret")
	if err := Run(context.Background(), append(valid, "helpful"), &out); err == nil || calls.Load() != 4 || !strings.Contains(err.Error(), "LLMR_KEY") {
		t.Fatal("rating must not fall back to grader authority")
	}
}

func TestOutcomesRejectRedirectAndRedactError(t *testing.T) {
	t.Setenv("LLMR_KEY", "test-app-secret")
	var calls atomic.Int32
	redirected := comparisonClient(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("redirect target must not be reached")
	})
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Location", redirected.base()+"/other")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"test-app-secret opaque-task"}}`))
	})
	var out bytes.Buffer
	args := []string{"outcomes", "report", "-port", strconv.Itoa(c.Port), "-decision", "dec-one", "-task", "opaque-task", "-evaluator", "app-v1", "-result", "unhelpful"}
	for i := 0; i < 2; i++ {
		err := Run(context.Background(), args, &out)
		if err == nil || strings.Contains(err.Error(), "test-app-secret") || strings.Contains(err.Error(), "opaque-task") || out.Len() != 0 {
			t.Fatal("report exposed sensitive values or ignored an error")
		}
	}
}
