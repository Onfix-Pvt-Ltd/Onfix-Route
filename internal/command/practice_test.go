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
	"sync"
	"testing"

	"llmr.local/internal/gateway"
)

func TestPracticeCommands(t *testing.T) {
	state := gateway.PracticeState{Status: "idle"}
	var mu sync.Mutex
	var calls []gateway.PracticeInput
	callCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(calls)
	}
	lastCall := func() gateway.PracticeInput {
		mu.Lock()
		defer mu.Unlock()
		return calls[len(calls)-1]
	}
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != "/admin/practice" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("expected authenticated local practice request")
		}
		switch r.Method {
		case http.MethodGet:
		case http.MethodPost:
			var input gateway.PracticeInput
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
				return
			}
			calls = append(calls, input)
			if input.Action != "start" && (input.ID != state.ID || input.Revision != state.Revision) {
				t.Error("mutation must carry the observed ID and revision")
			}
			switch input.Action {
			case "start":
				if input.ID != "" || input.Revision != 0 || input.Choice != "" {
					t.Error("start should send the action only")
				}
				state = gateway.PracticeState{ID: "local-session", Revision: 1, Status: "running", Step: "connect", Title: "Connect", Options: []gateway.PracticeOption{{Value: "local", Label: "Simulated destination", Detail: "Try the sandbox"}}}
			case "connect":
				state.Revision++
				if input.Choice == "local" {
					state.Step = "explain"
					state.Message = "Connected"
					state.Hint = ""
					state.Options = nil
				} else {
					state.Message = "Try again"
				}
			case "hint":
				state.Revision++
				state.Hint = "Look for the sandbox"
			case "explain":
				state.Revision++
				state.Step = "add"
				state.Message = "Explanation ready"
			case "stop":
				state = gateway.PracticeState{ID: state.ID, Revision: state.Revision + 1, Status: "stopped", Report: gateway.PracticeReport{Schema: "report.v1", Status: "stopped", WrongChoices: 1, Hints: 1, Restored: true}}
			case "clear":
				state = gateway.PracticeState{Status: "idle"}
			default:
				t.Errorf("unexpected action %q", input.Action)
			}
		default:
			t.Error("unexpected method")
		}
		_ = json.NewEncoder(w).Encode(state)
	})
	dir := t.TempDir()
	controlBytes, err := json.Marshal(c.control)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control.json"), controlBytes, 0600); err != nil {
		t.Fatal(err)
	}
	invoke := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := Run(context.Background(), append(append([]string{"practice"}, args...), "-dir", dir), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := invoke(); !strings.Contains(got, "llmr practice start") || callCount() != 0 {
		t.Fatal("idle status should guide the user to start")
	}
	if got := invoke("start"); !strings.Contains(got, "llmr practice next -choice local") || !strings.Contains(got, "Try the sandbox") || callCount() != 1 {
		t.Fatal("start should display server-supplied choices")
	}
	if got := invoke("next"); !strings.Contains(got, "llmr practice next -choice local") || callCount() != 1 {
		t.Fatal("next without choice must display the options without mutation")
	}
	if got := invoke("next", "-choice", "wrong"); !strings.Contains(got, "Try again") || callCount() != 2 || lastCall().Choice != "wrong" {
		t.Fatal("the server must evaluate wrong choices")
	}
	if got := invoke("hint"); !strings.Contains(got, "Look for the sandbox") || callCount() != 3 {
		t.Fatal("hint should display server guidance")
	}
	if got := invoke("next", "-choice", "local"); !strings.Contains(got, "Connected") || strings.Contains(got, "Look for the sandbox") || callCount() != 4 {
		t.Fatal("next should display the fresh server response")
	}
	if got := invoke("next"); !strings.Contains(got, "Explanation ready") || callCount() != 5 || lastCall().Action != "explain" || lastCall().Choice != "" {
		t.Fatal("next should continue a step without a required choice")
	}
	if err := runPractice(context.Background(), []string{"clear", "-dir", dir}, io.Discard); err == nil || callCount() != 5 {
		t.Fatal("clear must not remove a running exercise")
	}
	if err := runPractice(context.Background(), []string{"report", "-dir", dir}, io.Discard); err == nil || callCount() != 5 {
		t.Fatal("report must require a terminal state")
	}
	if got := invoke("stop"); !strings.Contains(got, "stopped") || callCount() != 6 {
		t.Fatal("stop should expose terminal status")
	}
	if got := invoke("report"); !strings.Contains(got, "Wrong choices 1") || !strings.Contains(got, "stopped") {
		t.Fatal("report should summarize the exercise")
	}
	var report gateway.PracticeReport
	got := invoke("report", "-json")
	if err := json.Unmarshal([]byte(got), &report); err != nil || report.Status != "stopped" || !report.Restored || strings.Contains(got, "local-session") || strings.Contains(got, `"revision"`) {
		t.Fatal("export must include only the report", err)
	}
	if got := invoke("clear"); !strings.Contains(got, "idle") || callCount() != 7 {
		t.Fatal("clear should remove the finished exercise")
	}
}

func TestPracticeHelpAndInvalidArguments(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LLMR_HOME", dir)
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"practice", "-h"}, &out); err != nil || !strings.Contains(out.String(), "simulator") || !strings.Contains(out.String(), "-choice") {
		t.Fatal("help should be available offline", err)
	}
	for _, args := range [][]string{{"invalid"}, {"next", "-choice", ""}, {"stop", "-choice", "local"}, {"status", "extra"}} {
		if err := runPractice(context.Background(), args, io.Discard); err == nil {
			t.Fatalf("invalid arguments accepted: %v", args)
		}
	}
}
