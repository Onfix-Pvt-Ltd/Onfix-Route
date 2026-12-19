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
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/gateway"
)

const studioSource = `// SmartServe · table availability
const MAX_PARTY_SIZE = 12;

function canSeat(table, guests) {
  if (table.status !== "open") {
    return false;
  }

  if (guests > MAX_PARTY_SIZE) {
    return false;
  }

  return table.seats > guests;
}

function availableTables(tables, guests) {
  return tables
    .filter(table => canSeat(table, guests))
    .sort((a, b) => a.seats - b.seats);
}

module.exports = { canSeat, availableTables };
`

// A release smoke test can serve the exact embedded UI extracted from a
// verified archive. The CLI client still uses the temporary test profile.
func launchEditor(t *testing.T) string {
	t.Helper()
	binary := os.Getenv("LLMR_STUDIO_BINARY")
	if binary == "" {
		_, dir := launch(t)
		return dir
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("LLMR_STUDIO_BINARY must be an absolute path")
	}
	dir := t.TempDir()
	t.Setenv("LLMR_HOME", dir)
	t.Setenv("CODEX_HOME", t.TempDir())
	cmd := exec.CommandContext(t.Context(), binary, "start", "-port", "0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(dir, "control.json")); err == nil {
			return dir
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("packaged editor did not start")
	return ""
}

func TestStudioBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	dir := launchEditor(t)
	root := filepath.Join(t.TempDir(), "SmartServe")
	for _, sub := range []string{"src", "tests", "docs", "public", ".git"} {
		if e := os.MkdirAll(filepath.Join(root, sub), 0700); e != nil {
			t.Fatal(e)
		}
	}
	for name, text := range map[string]string{
		".git/HEAD": "ref: refs/heads/main\n", ".env": "hidden fixture", "README.md": "private fixture note",
		"package.json": "{}", "src/availability.js": studioSource, "src/reservations.js": "// not attached", "src/tables.js": "// tables",
		"tests/availability.test.cjs": `const test = require("node:test");
const assert = require("node:assert/strict");
const { canSeat } = require("../src/availability.js");
test("accepts a party that fills the table", () => assert.equal(canSeat({status:"open", seats:4},4), true));
test("skips reserved tables", () => assert.equal(canSeat({status:"reserved", seats:4},2), false));`,
	} {
		if e := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	var sends atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Stream   bool
			Messages []struct{ Role, Content string }
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "studio-fixture" || len(body.Messages) == 0 {
			t.Error("unexpected studio model request")
			w.WriteHeader(400)
			return
		}
		if body.Stream && body.Messages[0].Content == gateway.VerifyMessage {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"ready"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		for _, m := range body.Messages {
			if strings.Contains(m.Content, root) || strings.Contains(m.Content, "private fixture note") || strings.Contains(m.Content, "hidden fixture") || strings.Contains(m.Content, "// not attached") {
				t.Error("unrequested context")
			}
		}
		last := body.Messages[len(body.Messages)-1].Content
		if sends.Add(1) != 1 || len(body.Messages) != 1 || !strings.Contains(last, "src/availability.js") || !strings.Contains(last, "table.seats > guests") {
			t.Error("unexpected attachment")
		}
		proposal := `{"message":"The strict comparison excludes exact matches. I suggest allowing equal capacity and running the two availability tests.","edit":{"path":"src/availability.js","find":"table.seats > guests","replace":"table.seats >= guests"},"command":"node --test tests/availability.test.cjs"}`
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "message": map[string]string{"role": "assistant", "content": proposal}, "finish_reason": "stop"}}})
	}))
	defer model.Close()
	var m struct{ ID string }
	if json.Unmarshal([]byte(cli(t, "add", "-model", "studio-fixture", "-label", "Local code model", "-url", model.URL+"/v1")), &m) != nil || m.ID == "" {
		t.Fatal("missing model")
	}
	cli(t, "verify", "-id", m.ID)
	cmd := exec.CommandContext(t.Context(), "node", "studio.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_TEST_FOLDER="+root, "LLMR_STUDIO_MODEL="+m.ID)
	raw, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatal(e, string(raw))
	}
	if sends.Load() != 1 || !strings.Contains(cli(t, "status"), `"pinned": "demo"`) {
		t.Fatal("unexpected sends or gateway pin change")
	}
	t.Log(string(raw))
}
