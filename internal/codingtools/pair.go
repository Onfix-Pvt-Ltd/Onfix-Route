package codingtools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	pluginRepo   = "openai/codex-plugin-cc"
	pluginID     = "codex@openai-codex"
	pluginMarket = "openai-codex"
)

// PairStatus contains classifications only. Native login output can include
// emails, account identifiers, key fragments and local paths.
type PairStatus struct {
	Tools      []Tool `json:"tools"`
	Node       string `json:"node"`
	Plugin     string `json:"plugin"`
	Ready      bool   `json:"ready"`
	CanInstall bool   `json:"can_install"`
	CanLaunch  bool   `json:"can_launch"`
	Reason     string `json:"reason"`
}

// The plugin's slash review commands are user-invoked only. Its installed
// rescue agent is the supported interface for a Claude-initiated handoff.
func pairInstruction(action string) string {
	const start = "Work interactively with the user as the lead in a Claude Code and Codex pair. Use the official OpenAI plugin via the Agent tool with subagent_type codex:codex-rescue for each Codex handoff. Only use the existing subscription logins. If the plugin is unavailable, a sign-in or limit interrupts the handoff, or no result returns, stop and tell the user. Never substitute a direct API call, request keys, buy credits or claim Codex participated without its output. Keep private data out of the handoff. "
	const finish = " Wait for the result, verify it against the project and report what Codex found or changed separately from your own work. Disclose any unresolved disagreements and tests you ran."
	switch action {
	case "review":
		return start + "Implement the requested change, then send the scope and relevant paths to Codex for an independent review before finishing. Explicitly request read-only analysis without edits. Reconcile the findings with the user." + finish
	case "challenge":
		return start + "Before making changes, outline a plan and forward that plan and the task constraints to Codex. Explicitly request a read-only critique with risks and alternatives, without edits. Show the revised plan and ask for approval before implementation." + finish
	case "delegate":
		return start + "Propose one bounded subtask for Codex with explicit file ownership, acceptance criteria and tests. Ask the user to approve the scope and any write access before delegation. Do not edit those files concurrently. Send only that approved assignment, requesting read-only work unless edits were explicitly approved." + finish
	}
	return ""
}

func PairAction(action string) bool { return action == "install" || pairInstruction(action) != "" }

func nodeState(text string) string {
	v, ok := strings.CutPrefix(strings.TrimSpace(text), "v")
	parts := strings.Split(v, ".")
	if !ok || len(parts) != 3 {
		return "unknown"
	}
	var numbers [3]uint64
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return "unknown"
		}
		numbers[i] = n
	}
	if numbers[0] < 18 || numbers[0] == 18 && numbers[1] < 18 {
		return "old"
	}
	return "ready"
}

func pluginState(markets, installed string) string {
	var sources []struct{ Name, Source, Repo string }
	var plugins []struct {
		ID, Scope string
		Enabled   *bool
	}
	if json.Unmarshal([]byte(markets), &sources) != nil || sources == nil ||
		json.Unmarshal([]byte(installed), &plugins) != nil || plugins == nil {
		return "unknown"
	}
	found := false
	for _, source := range sources {
		if source.Name == "" {
			return "unknown"
		}
		if !strings.EqualFold(source.Name, pluginMarket) {
			continue
		}
		if found || source.Name != pluginMarket || source.Source != "github" || !strings.EqualFold(source.Repo, pluginRepo) {
			return "conflict"
		}
		found = true
	}
	state := "missing"
	for _, p := range plugins {
		if p.ID == "" {
			return "unknown"
		}
		if !strings.HasPrefix(strings.ToLower(p.ID), "codex@") {
			continue
		}
		if !found || p.ID != pluginID || p.Scope != "user" || state != "missing" {
			return "conflict"
		}
		if p.Enabled == nil {
			return "unknown"
		}
		state = "disabled"
		if *p.Enabled {
			state = "ready"
		}
	}
	return state
}

// SubscriptionPair validates both classifications independently of the
// overall readiness flag. Never equate a successful login with plan access.
func SubscriptionPair(s PairStatus) bool {
	return s.Ready && s.CanLaunch && len(s.Tools) == 2 &&
		s.Tools[0].Name == "claude" && s.Tools[1].Name == "codex" &&
		accountIssue(s.Tools[0]) == "" && accountIssue(s.Tools[1]) == ""
}

func accountIssue(t Tool) string {
	label, account := "Claude Code", "a Claude subscription"
	if t.Name == "codex" {
		label, account = "Codex", "ChatGPT"
	}
	if !t.Installed {
		return "Install " + label + " and restart LLMR to find it on PATH."
	}
	if t.State == "signed_in" {
		if t.Name == "codex" && t.Billing == "ChatGPT" {
			return ""
		}
		if t.Name == "claude" {
			switch t.Billing {
			case "Claude Pro", "Claude Max", "Claude Ultra", "Claude Team", "Claude Enterprise":
				return ""
			}
		}
		if t.Billing == "API key" {
			return label + " is using an API key. Switch to " + account + " in the CLI and check again."
		}
	}
	return "Sign in to " + label + " with " + account + " and check again."
}

func (s *PairStatus) classify(block string) {
	s.Ready, s.CanInstall = false, false
	s.Reason = block
	if block != "" {
		return
	}
	for _, t := range s.Tools {
		if s.Reason = accountIssue(t); s.Reason != "" {
			return
		}
	}
	if s.Node != "ready" {
		s.Reason = "Install Node.js 18.18 or newer and restart LLMR to find it on PATH."
		return
	}
	switch s.Plugin {
	case "ready":
		s.Ready = true
	case "missing":
		s.CanInstall = true
		s.Reason = "Install the official Codex plugin for Claude Code to connect your accounts."
	case "disabled":
		s.Reason = "Enable codex@openai-codex in Claude Code’s /plugin menu and check again."
	case "conflict":
		s.Reason = "Check /plugin in Claude Code. Use only the user-scope Codex plugin from openai/codex-plugin-cc."
	default:
		s.Reason = "Couldn’t verify the plugin. Update Claude Code, check /plugin and try again."
	}
}

type pairSession struct {
	home, project       string
	env                 []string
	claude, codex, node command
	run                 func(context.Context, command, []string, string, []string) (string, string, bool)
	open                func(command, []string, string, []string) error
}

func newPair(project string) (*pairSession, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || !filepath.IsAbs(project) {
		return nil, errors.New(checkSettings)
	}
	dir, err := canonical(project)
	if err != nil {
		return nil, errors.New("Reopen the project and check again.")
	}
	p := &pairSession{home: home, project: dir, claude: resolve("claude", dir), codex: resolve("codex", dir), node: resolve("node", dir), run: inspectCLI, open: interactive}
	// The companion itself launches node and codex by name. Put the verified
	// directories first and remove relative and project-local search roots.
	cwd, err := os.Getwd()
	if err != nil {
		return nil, errors.New(checkSettings)
	}
	cwd, err = canonical(cwd)
	if err != nil {
		return nil, errors.New(checkSettings)
	}
	var paths []string
	for _, c := range []command{p.codex, p.node} {
		if c.path == "" {
			continue
		}
		path := c.path
		if len(c.prefix) > 0 {
			path = c.prefix[0]
			for range 4 {
				path = filepath.Dir(path)
			}
		}
		paths = append(paths, filepath.Dir(path))
	}
	paths = append(paths, safeDirs(os.Getenv("PATH"), excluded{cwd, dir, strings.EqualFold(cwd, home) || filepath.Dir(cwd) == cwd})...)
	for _, e := range pairEnv(os.Environ()) {
		key, _, _ := strings.Cut(e, "=")
		if !strings.EqualFold(key, "PATH") && !strings.EqualFold(key, "NoDefaultCurrentDirectoryInExePath") {
			p.env = append(p.env, e)
		}
	}
	p.env = append(p.env, "PATH="+strings.Join(paths, string(os.PathListSeparator)), "NoDefaultCurrentDirectoryInExePath=1")
	return p, nil
}

func (p *pairSession) check(ctx context.Context) PairStatus {
	return p.inspect(ctx, true)
}

// A direct exchange uses two installed CLIs. Only the interactive plugin
// workflows require a separate Node installation and plugin diagnostics.
func (p *pairSession) inspect(ctx context.Context, plugin bool) PairStatus {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	s := PairStatus{CanLaunch: runtime.GOOS == "windows", Tools: []Tool{{Name: "claude"}, {Name: "codex"}}, Node: "missing", Plugin: "unknown"}
	block := billingBlock(p.home, p.project)
	var sources, plugins string
	var wg sync.WaitGroup
	probe := func(c command, args []string, apply func(string, string, bool)) {
		if c.path == "" {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			apply(p.run(ctx, c, args, p.home, p.env))
		}()
	}
	for i, c := range []command{p.claude, p.codex} {
		t := &s.Tools[i]
		t.Installed, t.CanLaunch, t.State = c.path != "", c.path != "" && s.CanLaunch, "missing"
		args := []string{"login", "status"}
		if i == 0 {
			args = []string{"auth", "status", "--json"}
		}
		probe(c, args, func(out, diag string, ok bool) { t.State, t.Billing = parse(t.Name, out, diag, ok) })
	}
	if !plugin {
		wg.Wait()
		s.Node, s.Plugin = "", ""
		s.Reason = block
		for _, t := range s.Tools {
			if s.Reason == "" {
				s.Reason = accountIssue(t)
			}
		}
		s.Ready = s.Reason == ""
		return s
	}
	probe(p.node, []string{"--version"}, func(out, _ string, ok bool) {
		s.Node = "unknown"
		if ok {
			s.Node = nodeState(out)
		}
	})
	probe(p.claude, []string{"plugin", "marketplace", "list", "--json"}, func(out, _ string, ok bool) {
		if ok {
			sources = out
		}
	})
	probe(p.claude, []string{"plugin", "list", "--json"}, func(out, _ string, ok bool) {
		if ok {
			plugins = out
		}
	})
	wg.Wait()
	s.Plugin = pluginState(sources, plugins)
	s.classify(block)
	return s
}

func CheckPair(ctx context.Context, project string) (PairStatus, error) {
	p, err := newPair(project)
	if err != nil {
		return PairStatus{}, err
	}
	return p.check(ctx), nil
}

func StartPair(ctx context.Context, project, action string, valid func() bool) error {
	if !PairAction(action) {
		return errors.New("Choose a pairing workflow.")
	}
	p, err := newPair(project)
	if err != nil {
		return err
	}
	return p.start(ctx, action, p.check(ctx), valid)
}

func (p *pairSession) start(ctx context.Context, action string, s PairStatus, valid func() bool) error {
	if ctx.Err() != nil || !valid() {
		return errors.New("The session or project changed. Check again.")
	}
	if reason := billingBlock(p.home, p.project); reason != "" {
		return errors.New(reason)
	}
	if action == "install" {
		if !s.CanInstall || s.Plugin != "missing" {
			return errors.New("Plugin setup changed. Refresh the checks before installing.")
		}
		// Never accept a marketplace command or change an existing plugin's scope.
		args := []string{"plugin", "install", "codex", "--marketplace", pluginRepo, "--scope", "user", "--json"}
		out, _, ok := p.run(ctx, p.claude, args, p.home, p.env)
		var result struct{ Outcome, PluginID, Scope string }
		if !ok || json.Unmarshal([]byte(out), &result) != nil || result.Outcome != "ok" || result.PluginID != pluginID || result.Scope != "user" {
			return errors.New("Couldn’t confirm installation. Refresh, then check /plugin in Claude Code or install manually.")
		}
		return nil
	}
	if !s.Ready && s.Reason != "" {
		return errors.New(s.Reason)
	}
	instruction := pairInstruction(action)
	if !s.Ready || !s.CanLaunch || instruction == "" {
		return errors.New("Check the pairing requirements before launching.")
	}
	// Use interactive Claude Code. No task is submitted, permission checks
	// stay on and the project's own Claude settings cannot replace the login.
	return p.open(p.claude, []string{"--setting-sources", "user", "--permission-mode", "default", "--append-system-prompt", instruction}, p.project, p.env)
}
