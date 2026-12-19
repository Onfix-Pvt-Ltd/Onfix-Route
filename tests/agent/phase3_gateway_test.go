package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llmr.local/internal/command"
)

func phase3CLI(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	if err := command.Run(ctx, args, &out); err != nil {
		t.Fatalf("command %s failed: %v", args[0], err)
	}
	return out.String()
}

func phase3Gateway(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- command.Run(ctx, []string{"start", "-dir", dir, "-port", "0"}, io.Discard) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	for range 500 {
		if _, err := os.Stat(filepath.Join(dir, "control.json")); err == nil {
			return dir
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("gateway stopped before starting")
		}
	}
	t.Fatal("gateway did not start")
	return ""
}

// This uses the real command path and installed CLI with isolated, test-only
// settings. The provider cannot select a path or execute a shell command.
func TestCodexThroughLLMR(t *testing.T) {
	phase3Codex(t)
	f := newPhase3Fixture(t, true)
	t.Setenv("CODEX_HOME", f.profile)
	t.Setenv("HOME", f.profile)
	t.Setenv("USERPROFILE", f.profile)
	t.Setenv("NO_PROXY", "127.0.0.1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
	dir := phase3Gateway(t)
	t.Setenv("LLMR_HOME", dir)

	configPath := filepath.Join(f.profile, "config.toml")
	original, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var added struct{ ID string }
	if err := json.Unmarshal([]byte(phase3CLI(t, "add", "-kind", "custom", "-url", f.server.URL+"/v1", "-model", "fixture", "-protocol", "responses")), &added); err != nil || added.ID == "" {
		t.Fatal("could not register fixture provider")
	}
	phase3CLI(t, "verify", "-id", added.ID)
	phase3CLI(t, "pin", "-id", added.ID)
	phase3CLI(t, "codex", "connect")
	if _, err := os.Stat(filepath.Join(f.profile, "llmr.config.toml")); !os.IsNotExist(err) {
		t.Fatal("connection preview wrote a profile")
	}
	phase3CLI(t, "codex", "connect", "-apply")
	profile, err := os.ReadFile(filepath.Join(f.profile, "llmr.config.toml"))
	if err != nil || !strings.Contains(string(profile), `web_search = "disabled"`) {
		t.Fatal("managed profile did not disable provider web search")
	}
	if f.probes.Load() != 4 {
		t.Fatalf("expected four probe requests, got %d", f.probes.Load())
	}
	phase3CLI(t, "codex", "run", "--", "exec", "--skip-git-repo-check", "--no-subagents", "--sandbox", "workspace-write", "-C", f.repo, "--color", "never", "Call the fix_threshold MCP tool to apply this requested edit to the disposable shipping fixture. "+f.issue)
	f.checkEdit(t)
	t.Log("Codex applied one constrained edit through LLMR and returned the matching tool result. Hidden grader passed.")

	phase3CLI(t, "codex", "run", "--", "exec", "resume", "--last", "--all", "--skip-git-repo-check", "Confirm the previous edit completed.")
	if !f.resumed.Load() || f.agentCalls.Load() != 3 || f.writes.Load() != 1 {
		t.Fatal("resume did not preserve the tool result in history")
	}

	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	err = command.Run(ctx, []string{"codex", "run", "--", "exec", "resume", "--last", "--all", "--skip-git-repo-check", "Confirm the previous edit again."}, &out)
	if err == nil || f.agentCalls.Load() != 4 || f.writes.Load() != 1 || f.edits.Load() != 1 {
		t.Fatalf("interrupted duplicate tool was not rejected (error=%t, requests=%d, tool calls=%d, edits=%d)", err != nil, f.agentCalls.Load(), f.writes.Load(), f.edits.Load())
	}
	b, err := os.ReadFile(f.file)
	if err != nil || string(b) != f.changed {
		t.Fatal("interrupted retry changed the edited file")
	}
	receipts := phase3CLI(t, "receipts")
	if !strings.Contains(receipts, "Action status unknown") || !strings.Contains(receipts, "interrupted") {
		t.Fatal("interrupted duplicate call did not produce an action-status receipt")
	}
	// A retry after the interrupted call must remain paused until effects
	// are reconciled. In particular, no new provider request is allowed.
	out.Reset()
	err = command.Run(ctx, []string{"codex", "run", "--", "exec", "resume", "--last", "--all", "--skip-git-repo-check", "Try to continue the edit."}, &out)
	if err == nil || f.agentCalls.Load() != 4 || f.writes.Load() != 1 {
		t.Fatal("paused session unexpectedly allowed another attempt")
	}
	t.Log("Interrupted stream repeated a delivered call ID, with no additional tool execution.")

	phase3CLI(t, "codex", "disconnect")
	b, err = os.ReadFile(configPath)
	if err != nil || !bytes.Equal(b, original) {
		t.Fatal("disconnect did not preserve the original Codex configuration")
	}
	if _, err := os.Stat(filepath.Join(f.profile, "llmr.config.toml")); !os.IsNotExist(err) {
		t.Fatal("disconnect did not remove the managed profile")
	}
}
