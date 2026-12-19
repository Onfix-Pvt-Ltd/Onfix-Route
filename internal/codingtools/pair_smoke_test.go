package codingtools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Explicit opt-in. Exercises installed CLIs and the official companion's
// local setup report in a fresh folder. Never launch a task or echo stdout.
func TestInstalledPairSetup(t *testing.T) {
	version := os.Getenv("LLMR_PAIR_SMOKE_VERSION")
	if version == "" {
		t.Skip("set LLMR_PAIR_SMOKE_VERSION to the installed official plugin version for a native account check")
	}
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(version) {
		t.Fatal("invalid version")
	}
	p, err := newPair(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := p.check(t.Context())
	if !s.Ready {
		t.Fatal(s.Reason)
	}
	// Check that the exact interactive settings still load the user plugin.
	out, _, ok := p.run(t.Context(), p.claude, []string{"--setting-sources", "user", "--permission-mode", "default", "plugin", "list", "--json"}, p.project, p.env)
	var items []struct {
		ID, Scope, Version, InstallPath string
		Enabled                         bool
	}
	if !ok || json.Unmarshal([]byte(out), &items) != nil {
		t.Fatal("could not inspect the user plugin list")
	}
	root := filepath.Join(p.home, ".claude", "plugins", "cache", pluginMarket, "codex", version)
	found := false
	for _, item := range items {
		if item.ID == pluginID && item.Scope == "user" && item.Enabled && item.Version == version && filepath.Clean(item.InstallPath) == root {
			found = true
		}
	}
	if !found {
		t.Fatal("expected installed user plugin was not loaded")
	}
	script := filepath.Join(root, "scripts", "codex-companion.mjs")
	if info, err := settingsInfo(script); err != nil || !info.Mode().IsRegular() {
		t.Fatal("setup script not found in the user plugin cache")
	}
	out, _, ok = p.run(t.Context(), p.node, []string{script, "setup", "--json"}, p.project, p.env)
	var report struct {
		Ready bool
		Auth  struct {
			AuthMethod, Provider string
			Verified             bool
		}
	}
	if !ok || json.Unmarshal([]byte(out), &report) != nil || !report.Ready || !report.Auth.Verified || report.Auth.AuthMethod != "chatgpt" || (report.Auth.Provider != "" && report.Auth.Provider != "openai") {
		t.Fatal("plugin setup could not confirm a verified ChatGPT login")
	}
	t.Log("Native Claude subscription, user plugin and ChatGPT authentication verified. No model task submitted.")
}
