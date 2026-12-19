package codingtools

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"llmr.local/internal/collab"
	"llmr.local/internal/strictjson"
	"llmr.local/internal/terminal"
)

// Project-only runs use native file tools but do not start the interactive
// session or its MCP bridge. The role is assigned by the reviewed plan.
func (p *pairSession) projectCommand(tool string, edit bool) (command, []string, error) {
	c, args, err := p.turnCommand(tool, edit)
	if err != nil {
		return command{}, nil, err
	}
	if tool == "claude" {
		args = append(args, "--settings", `{"disableAllHooks":true}`)
	}
	if tool == "codex" {
		// --ignore-user-config does not exclude trusted repository config.
		// An empty TOML table can merge with inherited MCP definitions.
		for dir := p.project; ; dir = filepath.Dir(dir) {
			if !strings.EqualFold(dir, p.home) {
				reason := inspectSettings(dir, ".codex", "config.toml", func(raw []byte) string {
					var cfg struct {
						Servers map[string]any `toml:"mcp_servers"`
					}
					if toml.Unmarshal(raw, &cfg) != nil {
						return checkSettings
					}
					if len(cfg.Servers) > 0 {
						return "Project-only mode cannot use this folder's configured Codex MCP servers. Review them before opting into connected tools."
					}
					return ""
				})
				if reason != "" {
					return command{}, nil, errors.New(reason)
				}
			}
			if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || filepath.Dir(dir) == dir {
				break
			} else if !errors.Is(err, os.ErrNotExist) {
				return command{}, nil, errors.New(checkSettings)
			}
		}
		// Let the model catalog select classic tools or Code Mode. Models
		// with tool_mode=code_mode_only require the local host even for
		// a single read. The underlying sandbox and tool limits still apply.
		opts := []string{"exec", "--strict-config", "--ignore-rules", "--enable", "code_mode_host", "-c", "project_doc_max_bytes=0",
			"-c", "features.skip_host_skill_discovery=true", "-c", "suppress_unstable_features_warning=true",
			"-c", "mcp_servers={}"}
		for _, feature := range []string{
			"plugins", "apps", "hooks", "memories", "multi_agent_v2", "external_agent_memory_import",
			"skill_mcp_dependency_install", "image_generation", "computer_use", "browser_use",
			"browser_use_external", "in_app_browser",
		} {
			opts = append(opts, "--disable", feature)
		}
		args = append(opts, args[1:]...)
	}
	return c, args, nil
}

func RunProjectTurn(ctx context.Context, dir, tool, brief string, edit bool, valid func() bool, ready func()) (string, error) {
	p, err := newPair(dir)
	if err != nil {
		return "", err
	}
	return p.projectTurn(ctx, tool, brief, edit, valid, ready, terminal.RunProgramStarted)
}

func (p *pairSession) projectTurn(ctx context.Context, tool, brief string, edit bool, valid func() bool, ready func(), run func(context.Context, *exec.Cmd, func()) error) (string, error) {
	if valid == nil || ready == nil || !groupSafeText(brief) {
		return "", errReport
	}
	p.env = groupEnv(p.env)
	before, err := p.agentAccounts(ctx, valid)
	if err != nil {
		return "", err
	}
	c, args, err := p.projectCommand(tool, edit)
	if err != nil {
		return "", err
	}
	if !valid() || ctx.Err() != nil || c.path == "" {
		return "", errAccount
	}
	args, input, cleanup, err := preparePictures(ctx, tool, args, brief)
	defer cleanup()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(c.path, c.args(args)...)
	cmd.Env, cmd.Dir = p.env, p.project
	cmd.Stdin = strings.NewReader(input + "\n")
	var out turnOutput
	var diag capture
	cmd.Stdout, cmd.Stderr = &out, &diag
	if ctx.Err() != nil || !valid() {
		return "", errAccount
	}
	if run(ctx, cmd, ready) != nil {
		if err := turnFailure(tool, diag.buf.String()); err != errTurn {
			return "", err
		}
		// Some CLI versions put a quota or authentication error on stdout.
		// Report only a classified error, never the raw tool transcript.
		if !out.overflow {
			if _, classified := projectReport(tool, out.buf.Bytes(), edit); classified != nil && classified != errReport && classified != errTurn {
				return "", classified
			}
		}
		return "", errTurn
	}
	if out.overflow {
		return "", errReport
	}
	after, err := p.agentAccounts(ctx, valid)
	if err != nil {
		return "", err
	}
	if !slices.Equal(before.Tools, after.Tools) {
		return "", errAccount
	}
	raw := out.buf.Bytes()
	if tool == "claude" && len(collab.Input(ctx).Images) > 0 {
		raw, err = pictureResult(raw)
		if err != nil {
			return "", err
		}
	}
	return projectReport(tool, raw, edit)
}

func projectReport(tool string, raw []byte, edit bool) (string, error) {
	var text string
	switch tool {
	case "codex":
		// Never forward command output, a thought or an intermediate comment.
		scan := bufio.NewScanner(bytes.NewReader(raw))
		scan.Buffer(nil, 8<<20)
		s := groupStream{name: tool}
		line := 0
		for scan.Scan() {
			line++
			var e groupEvent
			if s.done || strictjson.Decode(scan.Bytes(), &e) != nil {
				return "", projectEventFailure("invalid_event", groupEvent{}, line, edit)
			}
			if e.Item.Type == "error" && e.Item.Message == codeModeDisabledNotice {
				return "", projectEventFailure("missing_code_host", e, line, edit)
			}
			// The native CLI may warn about missing metadata for a new
			// model before starting the turn. It is never a handoff.
			if s.started && !s.active && e.Type == "item.completed" && e.Item.Type == "error" &&
				e.Item.Severity == "warning" && strings.HasPrefix(e.Item.Message, "Model metadata for ") &&
				strings.HasSuffix(e.Item.Message, " not found. Defaulting to fallback metadata; this can degrade performance and cause issues.") &&
				e.Item.Text == "" && len(e.Error) == 0 {
				continue
			}
			if s.active && (e.Type == "item.started" || e.Type == "item.updated" || e.Type == "item.completed") {
				switch e.Item.Type {
				case "tool_call":
					// exec and wait are Code Mode envelopes. Continue scanning
					// *every* inner event and require a separate final answer.
					if e.Item.Namespace != "" {
						return "", projectEventFailure("namespaced_tool", e, line, edit)
					}
					switch e.Item.Tool {
					case "exec", "wait", "exec_command", "write_stdin", "shell_command", "shell", "update_plan", "read_file", "list_dir", "grep_files", "view_image":
						continue
					case "apply_patch":
						if !edit {
							return "", projectEventFailure("write_in_read_only", e, line, edit)
						}
						continue
					default:
						return "", projectEventFailure("unrecognized_tool", e, line, edit)
					}
				case "command_execution", "todo_list", "plan_update":
					continue
				case "file_change":
					if !edit {
						return "", projectEventFailure("write_in_read_only", e, line, edit)
					}
					continue
				case "mcp_tool_call", "web_search", "collab_tool_call":
					return "", projectEventFailure("external_tool", e, line, edit)
				}
			}
			if err := s.codex(e); err != nil {
				if e.Type == "error" || e.Type == "turn.failed" || e.Item.Type == "error" {
					diagnostic := string(e.Error) + " " + string(e.Message) + " " + e.Item.Message
					if strings.Contains(strings.ToLower(diagnostic), "code mode is unavailable") {
						return "", projectEventFailure("missing_code_host", e, line, edit)
					}
					return "", turnFailure(tool, diagnostic)
				}
				return "", projectEventFailure("unexpected_event", e, line, edit)
			}
		}
		if scan.Err() != nil || !s.done {
			return "", errReport
		}
		text = s.last
	case "claude":
		var result groupEvent
		if strictjson.Decode(raw, &result) != nil || result.Type != "result" || result.Subtype != "success" || result.Failed == nil || *result.Failed ||
			(result.APIKeySource != "" && result.APIKeySource != "none") || len(result.MCP) != 0 || result.Rate.IsUsingOverage {
			return "", turnFailure(tool, result.Subtype+" "+result.Result)
		}
		if len(result.Denied) > 0 {
			return "", errors.New("Claude Code could not use a requested tool. Check the task or use connected tools to review permissions.")
		}
		for _, calls := range result.Usage.ServerTools {
			if calls != 0 {
				return "", errReport
			}
		}
		for _, usage := range result.ModelUsage {
			if usage.WebSearchRequests != 0 {
				return "", errReport
			}
		}
		text = result.Result
	default:
		return "", errTurn
	}
	if !groupSafeText(text) {
		return "", errReport
	}
	return strings.TrimSpace(text), nil
}
