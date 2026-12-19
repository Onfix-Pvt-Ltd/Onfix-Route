package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"llmr.local/pkg/route"
)

func limitGeneration(f map[string]json.RawMessage, m route.Model) error {
	if m.OutputLimit == 0 {
		return nil
	}
	if m.BudgetUSD > 0 {
		for _, name := range []string{"best_of", "max_new_tokens", "audio", "web_search_options"} {
			if f[name] != nil {
				return errors.New("This request includes options outside the configured token budget. Remove " + name + ".")
			}
		}
	}
	key := "max_output_tokens"
	if m.Protocol == "chat" {
		if f[key] != nil {
			return errors.New("Use max_tokens or max_completion_tokens for Chat Completions.")
		}
		key = "max_tokens"
		if f["max_completion_tokens"] != nil {
			if f[key] != nil {
				return errors.New("Provide only one generation limit.")
			}
			key = "max_completion_tokens"
		}
	} else if f["max_tokens"] != nil || f["max_completion_tokens"] != nil || f["n"] != nil {
		return errors.New("Use max_output_tokens and a single response for this connection.")
	}
	if raw, ok := f[key]; ok {
		var n int
		if json.Unmarshal(raw, &n) != nil || n < 1 || n > m.OutputLimit {
			return errors.New("Choose a positive " + key + " at or below " + strconv.Itoa(m.OutputLimit) + ".")
		}
	} else {
		f[key] = json.RawMessage(strconv.Itoa(m.OutputLimit))
	}
	return nil
}

func checkResponses(f map[string]json.RawMessage, m route.Model, session bool) (map[string]string, error) {
	var model string
	if json.Unmarshal(f["model"], &model) != nil || model != "auto" {
		return nil, errors.New("Use the model alias auto. Choose its destination in Models.")
	}
	for _, key := range []string{"previous_response_id", "conversation", "prompt"} {
		if raw := f[key]; raw != nil && string(raw) != "null" {
			return nil, errors.New("Replay the input history over HTTP. Provider-side continuation is disabled.")
		}
	}
	for _, key := range []string{"store", "background"} {
		if raw := f[key]; raw != nil && string(raw) != "false" && string(raw) != "null" {
			return nil, errors.New("Use store=false and foreground HTTP Responses.")
		}
	}
	f["store"] = json.RawMessage("false")
	var tools []struct{ Type string }
	if raw := f["tools"]; raw != nil && json.Unmarshal(raw, &tools) != nil {
		return nil, errors.New("Provide an array of tool definitions.")
	}
	for _, tool := range tools {
		switch tool.Type {
		case "function", "custom", "namespace", "tool_search", "local_shell", "shell", "apply_patch", "computer", "computer_use_preview":
			if !session {
				return nil, errors.New("Send a stable X-LLMR-Session for client tools. Codex supplies its own session ID.")
			}
		default:
			if m.BudgetUSD > 0 || m.Local {
				return nil, errors.New("Server-side tools are unavailable on local or budgeted routes. Use client functions.")
			}
		}
	}
	history := map[string]string{}
	raw := f["input"]
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil && text != "" {
		return history, nil
	}
	var items []struct {
		Type    string          `json:"type"`
		ID      string          `json:"call_id"`
		Content json.RawMessage `json:"content"`
		Output  json.RawMessage `json:"output"`
	}
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return nil, errors.New("Include input text or a replayed input array.")
	}
	calls := map[string]string{}
	for _, item := range items {
		if item.Type == "item_reference" {
			return nil, errors.New("Include complete input items instead of stored references.")
		}
		if m.Local || m.BudgetUSD > 0 {
			for _, parts := range []json.RawMessage{item.Content, item.Output} {
				if len(parts) == 0 || parts[0] != '[' {
					continue
				}
				var values []struct{ Type string }
				if json.Unmarshal(parts, &values) != nil {
					return nil, errors.New("Check the input content array.")
				}
				for _, p := range values {
					switch p.Type {
					case "input_text", "output_text", "text", "refusal":
					default:
						return nil, errors.New("Only text parts are accepted on local or budgeted routes. Remove remote media and attachments.")
					}
				}
			}
		}
		if strings.HasSuffix(item.Type, "_call_output") {
			kind := strings.TrimSuffix(item.Type, "_output")
			if item.ID == "" || calls[item.ID] != kind || history[item.ID] != "" || len(item.Output) == 0 || bytes.Equal(item.Output, []byte("null")) {
				return nil, errors.New("Replay each tool call followed by its matching output exactly once.")
			}
			history[item.ID] = kind
		} else if strings.HasSuffix(item.Type, "_call") && item.ID != "" {
			if calls[item.ID] != "" {
				return nil, errors.New("Each call ID must appear only once in the replayed input.")
			}
			calls[item.ID] = item.Type
		}
	}
	if len(calls) != len(history) {
		return nil, errors.New("Include a matching output for every replayed tool call.")
	}
	return history, nil
}
