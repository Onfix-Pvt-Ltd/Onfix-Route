package codingtools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"llmr.local/internal/collab"
	"llmr.local/internal/terminal"
)

var errGroupDir = errors.New("An isolated temporary folder outside any Git project is required for group chat.")

func newGroup() (*pairSession, func(), error) {
	root, err := canonical(os.TempDir())
	if err != nil || !filepath.IsAbs(root) {
		return nil, nil, errGroupDir
	}
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, os.ErrNotExist) {
			return nil, nil, errGroupDir
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	dir, err := os.MkdirTemp(root, "llmr-group-")
	if err != nil {
		return nil, nil, errGroupDir
	}
	cleanup := func() { os.RemoveAll(dir) }
	p, err := newPair(dir)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	p.env = groupEnv(p.env)
	// Auth probes use the same isolated cwd, account environment and process
	// tree lifetime as the model command. Only status classifications escape.
	p.run = func(ctx context.Context, c command, args []string, _ string, env []string) (string, string, bool) {
		cmd := exec.Command(c.path, c.args(args)...)
		cmd.Dir, cmd.Env = dir, env
		var out, diag capture
		cmd.Stdout, cmd.Stderr = &out, &diag
		err := terminal.RunProgram(ctx, cmd)
		if ctx.Err() != nil || out.tooLarge || diag.tooLarge {
			return "", "", false
		}
		return out.buf.String(), diag.buf.String(), err == nil
	}
	return p, cleanup, nil
}

// Keep the native OS account and transport configuration from pairEnv.
// Other applications' credentials need not be visible to either subprocess.
func groupEnv(env []string) []string {
	var kept []string
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "PATH", "PATHEXT", "NODEFAULTCURRENTDIRECTORYINEXEPATH", "SYSTEMROOT", "WINDIR", "COMSPEC",
			"HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "LOCALAPPDATA", "APPDATA", "PROGRAMDATA",
			"PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMW6432", "TEMP", "TMP", "TMPDIR", "LANG", "LC_ALL",
			"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR":
			kept = append(kept, entry)
		}
	}
	return kept
}

func CheckGroup(ctx context.Context) (PairStatus, error) {
	p, cleanup, err := newGroup()
	if err != nil {
		return PairStatus{}, err
	}
	defer cleanup()
	return p.groupStatus(ctx), ctx.Err()
}

func (p *pairSession) groupStatus(ctx context.Context) PairStatus {
	// Do not start even a status probe with known unsafe account settings.
	if reason := billingBlock(p.home, p.project); reason != "" {
		return PairStatus{CanLaunch: runtime.GOOS == "windows", Reason: reason, Tools: []Tool{{Name: "claude"}, {Name: "codex"}}}
	}
	s := p.inspect(ctx, false)
	if s.Ready && !s.CanLaunch {
		s.Ready, s.Reason = false, "Subscription group chat requires Windows."
	}
	return s
}

func GroupReply(ctx context.Context, name, prompt string, valid func() bool) (string, error) {
	p, cleanup, err := newGroup()
	if err != nil {
		return "", err
	}
	defer cleanup()
	return p.groupReply(ctx, name, prompt, valid, terminal.RunProgram)
}

func (p *pairSession) groupCommand(name string) (command, []string, error) {
	switch name {
	case "claude":
		return p.claude, []string{"-p", "--restricted", "--safe-mode", "--strict-mcp-config", "--disable-slash-commands",
			"--no-session-persistence", "--permission-mode", "dontAsk", "--tools", "", "--settings", `{"disableAllHooks":true}`,
			"--output-format", "stream-json", "--verbose", "--include-hook-events"}, nil
	case "codex":
		base, args, err := p.turnCommand("codex", false)
		if err != nil {
			return command{}, nil, err
		}
		// Codex reports the experimental host-skill isolation notice as an
		// error item before turn.started. Suppress it for this process only.
		flags := []string{"exec", "--strict-config", "--ignore-rules", "-c", "project_doc_max_bytes=0",
			"-c", "features.skip_host_skill_discovery=true", "-c", "suppress_unstable_features_warning=true"}
		// Disable Code Mode itself as well as its host for text discussions.
		for _, feature := range []string{
			"shell_tool", "shell_snapshot", "unified_exec", "code_mode", "code_mode_only", "code_mode_host",
			"plugins", "hooks", "apps", "multi_agent_v2", "skill_mcp_dependency_install",
			"memories", "external_agent_memory_import", "image_generation",
			"computer_use", "browser_use", "browser_use_external", "in_app_browser",
		} {
			flags = append(flags, "--disable", feature)
		}
		return base, append(flags, args[1:]...), nil
	default:
		return command{}, nil, errors.New("Choose Codex or Claude Code for the group reply.")
	}
}

func groupSafeText(text string) bool {
	return strings.TrimSpace(text) != "" && collab.SafeTransfer(text) && !sensitiveReport.MatchString(text) &&
		!strings.ContainsFunc(text, func(ch rune) bool {
			return unicode.Is(unicode.Bidi_Control, ch) || unicode.IsControl(ch) && ch != '\n' && ch != '\t' && ch != '\r'
		})
}

func (p *pairSession) groupReply(ctx context.Context, name, prompt string, valid func() bool, run func(context.Context, *exec.Cmd) error) (string, error) {
	if len(prompt) > 512<<10 || !groupSafeText(prompt) {
		return "", errors.New("Share a shorter, redacted UTF-8 message for group chat.")
	}
	if ctx.Err() != nil || valid == nil || !valid() {
		return "", errors.New("The group chat was stopped.")
	}
	c, args, err := p.groupCommand(name)
	if err != nil {
		return "", err
	}
	status := p.groupStatus(ctx)
	if !status.Ready {
		return "", errors.New(status.Reason)
	}
	if reason := billingBlock(p.home, p.project); reason != "" {
		return "", errors.New(reason)
	}
	entries, err := os.ReadDir(p.project)
	if err != nil || len(entries) != 0 {
		return "", errGroupDir
	}
	if ctx.Err() != nil || !valid() {
		return "", errors.New("The group chat was stopped.")
	}
	child, stop := context.WithCancel(ctx)
	defer stop()
	prefix := "Answer as a text-only participant. Use only the supplied conversation. Do not invoke tools, read files, or take external actions.\n"
	if len(collab.Input(ctx).Images) > 0 {
		prefix = "Answer using the conversation and supplied images only. Do not invoke tools, read files or take external actions.\n"
	}
	args, input, cleanup, err := preparePictures(ctx, name, args, prefix+prompt)
	defer cleanup()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(c.path, c.args(args)...)
	cmd.Dir, cmd.Env = p.project, p.env
	if name == "claude" && len(collab.Input(ctx).Images) > 0 {
		input += "\n"
	}
	cmd.Stdin = strings.NewReader(input)
	stream := groupStream{name: name, stop: stop}
	var diag capture
	cmd.Stdout, cmd.Stderr = &stream, &diag
	err = run(child, cmd)
	if ctx.Err() != nil || !valid() {
		return "", errors.New("The group chat was stopped.")
	}
	if stream.err != nil {
		return "", stream.err
	}
	if err != nil {
		return "", groupFailure(name, diag.buf.String())
	}
	entries, err = os.ReadDir(p.project)
	if err != nil || len(entries) != 0 {
		return "", groupFailure(name, "tool activity")
	}
	return stream.finish()
}
