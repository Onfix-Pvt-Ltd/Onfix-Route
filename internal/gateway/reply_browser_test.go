package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

// Chrome uses the real dashboard and the real, single-use approval endpoint.
// Only provider HTTP is replaced. Nothing is routed to a user's model.
func TestReplyCheckBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("enable the offline Chrome suite with LLMR_BROWSER_TESTS=1")
	}
	f := setup(t, t.TempDir())
	var checks atomic.Int32
	f.local.Transport = matrixTransport(func(r *http.Request) (*http.Response, error) {
		raw := `{"models":[{"name":"offline-test:1"}]}`
		if r.Method == "POST" {
			var body struct {
				Model    string
				Messages []chatTurn
			}
			if checks.Add(1) != 1 || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "offline-test:1" || len(body.Messages) != 1 || body.Messages[0].Content != replyCheckText {
				t.Error("unexpected generation or history in reply check")
			}
			raw = replyOK
		}
		return &http.Response{Request: r, StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))}, nil
	})
	f.send(wsPath+"/connect", f.admin, object{"provider": "ollama"}, 200)
	cmd := exec.CommandContext(t.Context(), "node", "../../tests/e2e/reply-check.cjs")
	cmd.Env = append(os.Environ(), "LLMR_TEST_ORIGIN="+f.base, "LLMR_TEST_LOGIN="+f.admin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	items := catalogFor(t, f, "ollama")
	state := f.state()
	if checks.Load() != 1 || len(items) != 1 || items[0].Health.State != "ready" || state.Pinned != "demo" || len(state.Receipts) != 1 || state.Receipts[0].Scope != "reply_check" {
		t.Fatal("unexpected reply evidence or routing change")
	}
}
