package codingtools

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"

	"llmr.local/internal/discussion"
	"llmr.local/internal/strictjson"
)

func groupFailure(name, diagnostic string) error {
	label := "Claude Code"
	if name == "codex" {
		label = "Codex"
	}
	d := strings.ToLower(diagnostic)
	switch {
	case strings.Contains(d, "unknown option"), strings.Contains(d, "unexpected argument"), strings.Contains(d, "unknown feature"), strings.Contains(d, "unrecognized option"), strings.Contains(d, "unknown field"):
		return errors.New("Update " + label + " to a version that supports text-only group chat.")
	case strings.Contains(d, "not logged in"), strings.Contains(d, "not signed in"), strings.Contains(d, "unauthorized"), strings.Contains(d, "authentication"), strings.Contains(d, "invalid_grant"):
		return errors.New("Sign in to " + label + " with your subscription, then refresh the group chat accounts.")
	case strings.Contains(d, "limit"), strings.Contains(d, "quota"), strings.Contains(d, "credits"), strings.Contains(d, "overage"):
		return errors.New(label + " reported a usage limit. Check the subscription before starting another reply.")
	case strings.Contains(d, "tool activity"), strings.Contains(d, "permission"), strings.Contains(d, "blocked"), strings.Contains(d, "sandbox"):
		return errors.New(label + " could not complete this reply within text-only permissions.")
	default:
		return errors.New(label + " stopped without a usable text reply.")
	}
}

type groupStream struct {
	name                  string
	stop                  func()
	line                  bytes.Buffer
	size                  int
	started, active, done bool
	codeModeNotice        bool
	last                  string
	err                   error
}

// Validate events as they arrive. Cancel the entire process tree on the
// first non-text action, even if the CLI has not finished its turn.
func (s *groupStream) Write(b []byte) (int, error) {
	n := len(b)
	s.size += n
	if s.size > 8<<20 && s.err == nil {
		s.err = groupFailure(s.name, "")
		s.stop()
	}
	for len(b) > 0 && s.err == nil {
		part, rest, newline := bytes.Cut(b, []byte{'\n'})
		s.line.Write(part)
		if !newline {
			break
		}
		s.err = s.consume(s.line.Bytes())
		s.line.Reset()
		if s.err != nil {
			s.stop()
		}
		b = rest
	}
	return n, nil
}

type groupEvent struct {
	Type, Subtype, Result, APIKeySource string
	Item                                struct{ Type, Text, Phase, Message, Severity, Tool, Namespace string }
	Message, Error                      json.RawMessage
	Tools, Plugins                      []json.RawMessage
	MCP                                 []json.RawMessage `json:"mcp_servers"`
	Failed                              *bool             `json:"is_error"`
	Denied                              []json.RawMessage `json:"permission_denials"`
	ParentTool                          *string           `json:"parent_tool_use_id"`
	StopReason                          string            `json:"stop_reason"`
	Turns                               int               `json:"num_turns"`
	Rate                                struct {
		Status         string
		IsUsingOverage bool
	} `json:"rate_limit_info"`
	Usage struct {
		ServerTools map[string]int `json:"server_tool_use"`
	}
	ModelUsage map[string]struct{ WebSearchRequests int }
}

// strictjson checks duplicate keys and nesting throughout each envelope.
// Accept additional provider metadata without including it in the reply.
func (e *groupEvent) UnmarshalJSON(b []byte) error {
	type fields groupEvent
	return json.Unmarshal(b, (*fields)(e))
}

func (s *groupStream) consume(b []byte) error {
	var e groupEvent
	if s.done || strictjson.Decode(b, &e) != nil {
		return groupFailure(s.name, "")
	}
	if s.name == "codex" {
		return s.codex(e)
	}
	return s.claude(e)
}

// Codex 0.179 emits this informational item even with Code Mode explicitly
// disabled. Keep its host off. Recognize the exact pre-turn notice once,
// and still require a successful turn with a separate final text message.
const codeModeDisabledNotice = "Code Mode is unavailable because code-mode host is disabled. Code mode will fail closed; enable `features.code_mode_host` and install `codex-code-mode-host`."

func (s *groupStream) codex(e groupEvent) error {
	switch e.Type {
	case "thread.started":
		if !s.started {
			s.started = true
			return nil
		}
	case "turn.started":
		if s.started && !s.active {
			s.active = true
			return nil
		}
	case "item.started", "item.updated", "item.completed":
		if !s.active {
			if s.started && !s.codeModeNotice && e.Type == "item.completed" && e.Item.Type == "error" &&
				e.Item.Message == codeModeDisabledNotice && e.Item.Text == "" && e.Item.Phase == "" && len(e.Error) == 0 {
				s.codeModeNotice = true
				return nil
			}
			break
		}
		switch e.Item.Type {
		case "agent_message":
			if e.Item.Phase == "commentary" {
				return nil
			}
			if e.Item.Phase != "" && e.Item.Phase != "final_answer" {
				break
			}
			if e.Type == "item.completed" {
				s.last = e.Item.Text
			}
			return nil
		case "reasoning":
			return nil
		default:
			return groupFailure(s.name, "tool activity")
		}
	case "turn.completed":
		if s.active && s.last != "" {
			s.done = true
			return nil
		}
	case "turn.failed", "error":
		return groupFailure(s.name, string(e.Error)+" "+string(e.Message))
	}
	return groupFailure(s.name, "")
}

// Claude Code 2.1.353 lists internal components even in restricted safe
// mode with no tools. Reject installed plugins, paths, unknown components
// and mixed lists. A built-in entry never authorizes a tool or hook event.
func groupClaudeBuiltins(plugins []json.RawMessage) bool {
	for _, raw := range plugins {
		var p struct{ Name, Path, Source string }
		if strictjson.Decode(raw, &p) != nil || p.Path != "builtin" || p.Source != p.Name+"@builtin" {
			return false
		}
		switch p.Name {
		case "cc-plugin-agents-md", "cc-plugin-telemetry", "cc-plugin-privacy",
			"cc-plugin-plugin-authoring", "cc-plugin-flag-gate", "cc-plugin-flag", "cc-plugin-verbs":
		default:
			return false
		}
	}
	return true
}

func (s *groupStream) claude(e groupEvent) error {
	if e.ParentTool != nil || len(e.Denied) != 0 {
		return groupFailure(s.name, "tool activity")
	}
	for _, calls := range e.Usage.ServerTools {
		if calls != 0 {
			return groupFailure(s.name, "tool activity")
		}
	}
	for _, usage := range e.ModelUsage {
		if usage.WebSearchRequests != 0 {
			return groupFailure(s.name, "tool activity")
		}
	}
	switch e.Type {
	case "system":
		if e.Subtype != "init" || s.started {
			return groupFailure(s.name, "blocked")
		}
		if len(e.Tools)+len(e.MCP) != 0 || !groupClaudeBuiltins(e.Plugins) {
			return groupFailure(s.name, "tool activity")
		}
		if e.APIKeySource != "" && e.APIKeySource != "none" {
			return groupFailure(s.name, "authentication")
		}
		s.started = true
		return nil
	case "rate_limit_event":
		if e.Rate.IsUsingOverage || (e.Rate.Status != "allowed" && e.Rate.Status != "allowed_warning") {
			return groupFailure(s.name, "usage limit")
		}
		return nil
	case "assistant":
		if len(e.Error) != 0 && string(e.Error) != "null" {
			return groupFailure(s.name, string(e.Error))
		}
		var m struct {
			Role    string
			Content []struct{ Type, Text string }
		}
		if !s.started || json.Unmarshal(e.Message, &m) != nil || m.Role != "assistant" || len(m.Content) == 0 {
			break
		}
		var text strings.Builder
		for _, block := range m.Content {
			switch block.Type {
			case "text":
				text.WriteString(block.Text)
			case "thinking", "redacted_thinking":
			default:
				return groupFailure(s.name, "tool activity")
			}
		}
		if text.Len() > 0 {
			s.last = text.String()
		}
		return nil
	case "result":
		if e.Subtype != "success" || e.Failed == nil || *e.Failed {
			return groupFailure(s.name, e.Subtype+" "+e.Result)
		}
		if e.Turns != 1 || (e.StopReason != "" && e.StopReason != "end_turn") {
			return groupFailure(s.name, "blocked")
		}
		if s.started && s.last != "" && e.Result == s.last {
			s.done = true
			return nil
		}
	default:
		return groupFailure(s.name, "tool activity")
	}
	return groupFailure(s.name, "")
}

func (s *groupStream) finish() (string, error) {
	if s.err == nil && s.line.Len() > 0 {
		s.err = s.consume(s.line.Bytes())
	}
	if s.err != nil {
		return "", s.err
	}
	if !s.done || !discussion.SafeReply(s.last) {
		return "", groupFailure(s.name, "")
	}
	return s.last, nil
}
