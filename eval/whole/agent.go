package whole

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"llmr.local/eval/code"
	"llmr.local/eval/fixture"
	"llmr.local/internal/chat"
)

const codeInstruction = "Fix the repository issue by replacing just the return expression. First call read_file with an empty JSON object. Then call replace_return with a JSON object containing only a replacement string. Use the existing parameter names, decimal integer or Boolean literals, parentheses, arithmetic (+, -, *, /, %), comparisons, and Boolean operators (&&, ||, !). No calls or additional statements. Intermediate integers must be between -1000000000 and 1000000000. Trust only the stated input contract. After the edit is applied, acknowledge completion in plain text."

type message struct {
	Role       string     `json:"role"`
	Content    *string    `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function callFunction `json:"function"`
}

type callFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type toolSchema struct {
	Type                 string                  `json:"type"`
	Properties           map[string]toolProperty `json:"properties"`
	Required             []string                `json:"required,omitempty"`
	AdditionalProperties bool                    `json:"additionalProperties"`
}

type toolProperty struct {
	Type string `json:"type"`
}

type toolDefinition struct {
	Type     string `json:"type"`
	Function struct {
		Name        string     `json:"name"`
		Description string     `json:"description"`
		Parameters  toolSchema `json:"parameters"`
	} `json:"function"`
}

type request struct {
	Model         string           `json:"model"`
	Messages      []message        `json:"messages"`
	Stream        bool             `json:"stream"`
	StreamOptions map[string]bool  `json:"stream_options"`
	MaxTokens     int              `json:"max_tokens"`
	Tools         []toolDefinition `json:"tools,omitempty"`
	ToolChoice    any              `json:"tool_choice,omitempty"`
}

func textMessage(role, content string) message {
	return message{Role: role, Content: &content}
}

func appendToolResponse(history []message, result chat.Result, content string) []message {
	return append(history,
		message{Role: "assistant", ToolCalls: []toolCall{{
			ID: result.ToolID, Type: "function",
			Function: callFunction{Name: result.ToolName, Arguments: result.ToolArgs},
		}}},
		message{Role: "tool", ToolCallID: result.ToolID, Content: &content},
	)
}

func body(model string, limit int, messages []message, tool string) []byte {
	r := request{Model: model, Messages: messages, Stream: true,
		StreamOptions: map[string]bool{"include_usage": true}, MaxTokens: limit}
	if tool != "" {
		var definition toolDefinition
		definition.Type = "function"
		definition.Function.Name = tool
		definition.Function.Parameters.Type = "object"
		definition.Function.Parameters.Properties = make(map[string]toolProperty)
		if tool == "read_file" {
			definition.Function.Description = "Read the virtual file named in the issue."
		} else {
			definition.Function.Description = "Replace just the return expression in the virtual file."
			definition.Function.Parameters.Properties["replacement"] = toolProperty{Type: "string"}
			definition.Function.Parameters.Required = []string{"replacement"}
		}
		r.Tools = []toolDefinition{definition}
		r.ToolChoice = map[string]any{"type": "function", "function": map[string]string{"name": tool}}
	}
	// Every request field is a string, integer, boolean or statically shaped
	// container, so marshaling cannot produce an unsupported-type error.
	encoded, _ := json.Marshal(r)
	return encoded
}

// play provides at most three requests per code task (read, replace, finish)
// and one request per invoice. All tool effects are local and virtual.
func play(t fixture.Task, model string, limit int, ask func(action string, body []byte) chat.Result) (status string, edits int) {
	if t.Grade == nil || limit <= 0 {
		return "invalid", 0
	}
	if t.Family == "invoice" {
		messages := make([]message, 0, len(t.Messages))
		for _, msg := range t.Messages {
			messages = append(messages, textMessage(msg.Role, msg.Content))
		}
		r := ask("invoice", body(model, limit, messages, ""))
		if status := streamStatus(r, 0); status != "" {
			return status, 0
		}
		if !cleanText(r) {
			return "invalid", 0
		}
		return grade(t, r.Text), 0
	}
	if t.Family != "code" {
		return "invalid", 0
	}
	path, source, issue := code.Source(t.ID)
	if path == "" {
		return "invalid", 0
	}
	history := []message{
		textMessage("system", codeInstruction),
		textMessage("user", fmt.Sprintf("Issue: %s\n\nFile: %s", issue, path)),
	}
	read := ask("read", body(model, limit, history, "read_file"))
	if status := streamStatus(read, 0); status != "" {
		return status, 0
	}
	if !cleanTool(read, "read_file") || !emptyObject(read.ToolArgs) {
		return "invalid", 0
	}
	history = appendToolResponse(history, read, source)

	edit := ask("edit", body(model, limit, history, "replace_return"))
	if status := streamStatus(edit, 0); status != "" {
		return status, 0
	}
	if !cleanTool(edit, "replace_return") || edit.ToolID == read.ToolID || code.ValidateEdit(t.ID, edit.ToolArgs) != nil {
		return "invalid", 0
	}
	// Validation parses, applies and type-checks the edit in a fresh virtual
	// file. Preserve that accepted operation for the hidden grade at the end.
	history = appendToolResponse(history, edit, "Edit applied.")

	finish := ask("finish", body(model, limit, history, ""))
	if status := streamStatus(finish, 1); status != "" {
		return status, 1
	}
	if finish.Finish == "tool_calls" && finish.ToolName == "replace_return" {
		return "duplicate", 1
	}
	if !cleanText(finish) {
		return "invalid", 1
	}
	return grade(t, edit.ToolArgs), 1
}

func grade(t fixture.Task, response string) string {
	if t.Grade(response) != nil {
		return "incorrect"
	}
	return "passed"
}

func cleanText(r chat.Result) bool {
	return r.Finish == "stop" && strings.TrimSpace(r.Text) != "" && !r.HasTool && r.ToolName == "" && r.ToolID == "" && r.ToolArgs == ""
}

func cleanTool(r chat.Result, name string) bool {
	return r.Finish == "tool_calls" && r.Text == "" && r.ToolName == name && safeToolID(r.ToolID)
}

func safeToolID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func emptyObject(args string) bool {
	var fields map[string]json.RawMessage
	return len(args) <= 4096 && json.Unmarshal([]byte(args), &fields) == nil && fields != nil && len(fields) == 0
}

// streamStatus distinguishes an unsuccessful upstream attempt, interrupted
// stream and malformed protocol. A partially observed tool call is never run.
func streamStatus(r chat.Result, edits int) string {
	if r.Err == nil {
		if !r.Done {
			return "interrupted"
		}
		return ""
	}
	// The edit was accepted but the final acknowledgement was interrupted.
	// Even an upstream error before its first delta leaves the completed edit
	// in place, and we never try the edit or acknowledgement again.
	if edits != 0 {
		return "interrupted"
	}
	var httpError chat.HTTPError
	if errors.As(r.Err, &httpError) {
		return "failed"
	}
	switch r.Err.Error() {
	case "invalid or failed stream", "unexpected stream choice", "unexpected function index", "output limit exceeded", "data after end of stream":
		return "invalid"
	}
	if errors.Is(r.Err, io.EOF) || errors.Is(r.Err, io.ErrUnexpectedEOF) || errors.Is(r.Err, context.Canceled) || errors.Is(r.Err, context.DeadlineExceeded) ||
		r.Text != "" || r.ToolName != "" || r.ToolID != "" || r.ToolArgs != "" || r.Finish != "" {
		return "interrupted"
	}
	return "failed"
}
