package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/command"
)

// Exercise the packaged CLI's start function, including its real HTTP server
// and control file. The state and simulated application live only in TempDir.
func launch(t *testing.T) (func(), string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("LLMR_HOME", dir)
	t.Setenv("CODEX_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- command.Run(ctx, []string{"start", "-port", "0"}, io.Discard) }()
	stop := func() {
		if cancel == nil {
			return
		}
		cancel()
		cancel = nil
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(stop)
	for range 500 {
		if _, err := os.Stat(filepath.Join(dir, "control.json")); err == nil {
			return stop, dir
		}
		select {
		case err := <-done:
			cancel()
			cancel = nil
			t.Fatal(err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("server not ready")
	return nil, ""
}

func cli(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	err := command.Run(t.Context(), args, &out)
	if err != nil {
		t.Fatalf("%s failed: %v", args[0], err)
	}
	return strings.TrimSpace(out.String())
}

func TestConnectThroughRestore(t *testing.T) {
	stop, _ := launch(t)
	path := filepath.Join(t.TempDir(), ".env")
	original := "MY_APP=1\r\nOPENAI_API_KEY=keep-this-key\r\nOPENAI_MODEL=custom"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	key := cli(t, "key")
	preview := cli(t, "connect", "-file", path)
	if read() != original || strings.Contains(preview, key) || strings.Contains(preview, "keep-this-key") {
		t.Fatal("unsafe preview")
	}
	if !strings.Contains(cli(t, "connect", "-file", path, "-apply"), "Connected.") || !strings.Contains(read(), "OPENAI_API_KEY="+key) || !strings.Contains(read(), "OPENAI_MODEL=auto") {
		t.Fatal("settings missing")
	}
	if !strings.Contains(cli(t, "receipts"), "completed") {
		t.Fatal("stream wasn't verified")
	}
	stop()
	cli(t, "disconnect", "-file", path)
	if read() != original {
		t.Fatal("settings did not round trip")
	}
}

func provider(t *testing.T) (string, *atomic.Int32) {
	count := new(atomic.Int32)
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model  string
			Stream bool
		}
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "test/model" || r.Header.Get("Authorization") != "" {
			t.Error("wrong destination, model or leaked credential")
			w.WriteHeader(400)
			return
		}
		count.Add(1)
		if !body.Stream {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"fixture","object":"chat.completion","created":123,"model":"test/model","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Local reply"}}],"usage":{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, delta := range []string{`{"role":"assistant","content":""}`, `{"content":"Local "}`, `{"content":"reply"}`} {
			fmt.Fprintf(w, "data: "+`{"id":"fixture","object":"chat.completion.chunk","created":123,"model":"test/model","choices":[{"index":0,"delta":%s,"finish_reason":null}]}`+"\n\n", delta)
			w.(http.Flusher).Flush()
		}
		io.WriteString(w, "data: "+`{"id":"fixture","object":"chat.completion.chunk","created":123,"model":"test/model","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14}}`+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(h.Close)
	return h.URL + "/v1", count
}

func TestPinnedChat(t *testing.T) {
	launch(t)
	base, count := provider(t)
	saved := cli(t, "add", "-url", base, "-model", "test/model")
	var m struct{ ID string }
	if json.Unmarshal([]byte(saved), &m) != nil || m.ID == "" {
		t.Fatal("missing ID")
	}
	cli(t, "verify", "-id", m.ID)
	cli(t, "pin", "-id", m.ID)
	if !strings.Contains(cli(t, "preview"), "test/model") || count.Load() != 1 {
		t.Fatal("unexpected probe")
	}
	if cli(t, "test") != "Local reply" || count.Load() != 2 {
		t.Fatal("stream not delivered")
	}
	if os.Getenv("LLMR_SDK_TESTS") == "1" {
		var s struct {
			URL string `json:"base_url"`
		}
		if err := json.Unmarshal([]byte(cli(t, "status")), &s); err != nil {
			t.Fatal(err)
		}
		for _, cmd := range [][]string{{"python", "client.py"}, {"node", "client.cts"}} {
			child := exec.CommandContext(t.Context(), cmd[0], cmd[1])
			child.Env = append(os.Environ(), "LLMR_TEST_URL="+s.URL, "LLMR_TEST_KEY="+cli(t, "key"), "NO_PROXY=127.0.0.1")
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			} else {
				t.Log(string(out))
			}
		}
		if count.Load() != 6 {
			t.Fatal("unexpected SDK attempts", count.Load())
		}
	}
	cli(t, "undo")
	if !strings.Contains(cli(t, "preview"), "Simulated") {
		t.Fatal("undo failed")
	}
	cli(t, "remove", "-id", m.ID)
}

func TestDashboard(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	url, count := provider(t)
	native, nativeCount := nativeProvider(t)
	_, lookErr := exec.LookPath("codex")
	smoke := lookErr == nil
	cmd := exec.CommandContext(t.Context(), "node", "dashboard.cjs")
	cmd.Env = append(os.Environ(), "LLMR_FIXTURE="+url, "LLMR_NATIVE="+native, fmt.Sprintf("LLMR_INSTALLED=%t", smoke), "LLMR_CONTROL="+filepath.Join(dir, "control.json"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	} else {
		t.Log(string(out))
	}
	if smoke && nativeCount.Load() != 6 {
		t.Fatal("expected six native calls including one interrupted tool", nativeCount.Load())
	}
	if count.Load() != 2 {
		t.Fatal("expected only verification and explicit test", count.Load())
	}
}
