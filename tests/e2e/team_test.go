package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"llmr.local/internal/collab"
	"llmr.local/internal/gateway"
)

// A real dashboard session against three deterministic local model identities.
// Responses depend on the received handoff, not merely the order of the calls.
func TestCodingTeamBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("enable browser tests")
	}
	dir := launchEditor(t)
	root := filepath.Join(t.TempDir(), "SmartServe")
	for _, sub := range []string{"src", "tests", "public", "docs", ".git"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".env": "excluded-data", "README.md": "unrelated-note", "package.json": "{}", "src/availability.js": studioSource, "src/tables.js": "// unshared", "src/reservations.js": "// unshared", "tests/availability.test.cjs": "// tests"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	hits := map[string]int{}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model    string
			Stream   bool
			Messages []struct{ Role, Content string }
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Messages) != 1 || in.Messages[0].Role != "user" {
			t.Error("bad request")
			w.WriteHeader(400)
			return
		}
		message := in.Messages[0].Content
		if in.Stream && message == gateway.VerifyMessage {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"ready"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		for _, s := range []string{"private-manual", "unshared", "excluded-data", "unrelated-note", root} {
			if strings.Contains(message, s) {
				t.Error("context leak")
			}
		}
		_, raw, _ := strings.Cut(message, "\n")
		var p struct {
			Context collab.Context
			Draft   string
			Reviews []collab.Feedback
		}
		if json.Unmarshal([]byte(raw), &p) != nil {
			t.Error("expected structured context")
			w.WriteHeader(400)
			return
		}
		q := p.Context.Prompt
		mu.Lock()
		hits[in.Model]++
		mu.Unlock()
		var reply string
		switch {
		case strings.HasPrefix(q, "Improve the UI"):
			if in.Model != "willow" || p.Context.Document != nil || len(p.Context.History) > 0 {
				t.Error("wrong initial route")
			}
			reply = "Keep capacity visible beside each table."
		case strings.HasPrefix(q, "Optimize the ranking"):
			if in.Model != "swift" || p.Context.Document != nil || len(p.Context.History) != 1 || !strings.Contains(p.Context.History[0].Answer, "capacity visible") {
				t.Error("Auto lost group history")
			}
			reply = "Filter unavailable tables before sorting."
		case strings.HasPrefix(q, "Stop this"):
			if len(p.Context.History) != 0 || in.Model != "atlas" {
				t.Error("another group leaked")
			}
			select {
			case <-r.Context().Done():
			case <-time.After(7 * time.Second):
			}
			return
		case strings.HasPrefix(q, "Optimize capacity"):
			if len(p.Context.History) != 2 || p.Context.Document == nil || p.Context.Document.Text != studioSource || p.Context.Document.Path != "src/availability.js" {
				t.Error("wrong file or handoff")
			}
			switch {
			case p.Draft == "" && in.Model == "swift":
				reply = `{"message":"Accept exact matches without changing sorting.","edit":{"path":"src/availability.js","find":"seats > guests","replace":"seats >= guests"},"command":"echo draft-only"}`
			case strings.Contains(p.Draft, "draft-only") && len(p.Reviews) == 0 && in.Model == "atlas":
				reply = "Test equal seats, one guest over capacity and reserved tables."
			case strings.Contains(p.Draft, "draft-only") && len(p.Reviews) == 0 && in.Model == "willow":
				reply = "Keep the capacity label consistent with availability."
			case strings.Contains(p.Draft, "draft-only") && len(p.Reviews) == 2 && in.Model == "swift":
				for _, word := range []string{"reserved tables", "capacity label"} {
					if !strings.Contains(p.Reviews[0].Text+p.Reviews[1].Text, word) {
						t.Error("missing critique")
					}
				}
				reply = `{"message":"Allow exact-fit bookings. Keep the reserved-table check and test the capacity boundary.","edit":{"path":"src/availability.js","find":"table.seats > guests","replace":"table.seats >= guests"},"command":"node --test tests/availability.test.cjs"}`
			default:
				t.Error("participant or handoff mismatch")
			}
		default:
			t.Error("unexpected user task")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "message": map[string]string{"role": "assistant", "content": reply}, "finish_reason": "stop"}}})
	}))
	defer model.Close()
	ids := map[string]string{}
	for _, spec := range []struct{ id, name string }{{"willow", "Willow UI"}, {"swift", "Swift Core"}, {"atlas", "Atlas QA"}} {
		var m struct{ ID string }
		if json.Unmarshal([]byte(cli(t, "add", "-model", spec.id, "-label", spec.name, "-url", model.URL+"/v1")), &m) != nil || m.ID == "" {
			t.Fatal("add local model")
		}
		cli(t, "verify", "-id", m.ID)
		ids[spec.id] = m.ID
	}
	data, _ := json.Marshal(ids)
	cmd := exec.CommandContext(t.Context(), "node", "team.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_TEST_FOLDER="+root, "LLMR_TEAM_IDS="+string(data))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	if !strings.Contains(cli(t, "status"), `"pinned": "demo"`) {
		t.Fatal("changed gateway pin")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 3 || hits["willow"] != 2 || hits["swift"] != 3 || hits["atlas"] != 2 {
		t.Fatal(hits)
	}
	t.Log(string(out))
}
