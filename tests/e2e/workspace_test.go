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

	"llmr.local/internal/gateway"
)

// Every generation in this browser test stays inside a disposable profile.
func TestWorkspaceBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	var sends atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Stream   bool
			Messages []struct{ Role, Content string }
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "fixture" || len(body.Messages) == 0 {
			t.Error("invalid fixture call")
			w.WriteHeader(400)
			return
		}
		if body.Stream && body.Messages[0].Content == gateway.VerifyMessage {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: "+`{"choices":[{"index":0,"delta":{"content":"ready"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		if sends.Add(1) != 1 || len(body.Messages) != 3 || !strings.Contains(body.Messages[1].Content, "simulated") || body.Messages[2].Content != "What went to this device?" {
			t.Error("history not explicitly transferred")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"Received two messages and a demo reply."},"finish_reason":"stop"}]}`)
	}))
	defer provider.Close()
	var m struct{ ID string }
	if json.Unmarshal([]byte(cli(t, "add", "-model", "fixture", "-label", "Local test model", "-url", provider.URL+"/v1")), &m) != nil || m.ID == "" {
		t.Fatal("test model creation")
	}
	cli(t, "verify", "-id", m.ID)
	cmd := exec.CommandContext(t.Context(), "node", "workspace.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"))
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(output))
	}
	if sends.Load() != 1 || !strings.Contains(cli(t, "status"), `"pinned": "demo"`) {
		t.Fatal("unexpected generation or route change")
	}
	t.Log(string(output))
}
