package messages

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"llmr.local/internal/responses"
)

type object map[string]json.RawMessage

func decodeObject(raw []byte) (object, bool) {
	var fields object
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, false
	}
	// The native protocol uses lowercase field names for control structures.
	// Reject ambiguous case aliases. Tool input itself is decoded separately.
	for key := range fields {
		if key != strings.ToLower(key) {
			return nil, false
		}
	}
	return fields, true
}

func isNull(raw []byte) bool {
	return len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func stringValue(raw []byte) (string, bool) {
	var value string
	ok := !isNull(raw) && json.Unmarshal(raw, &value) == nil
	return value, ok
}

func number(raw []byte) (int, bool) {
	var value int
	ok := !isNull(raw) && json.Unmarshal(raw, &value) == nil && value >= 0
	return value, ok
}

func (o object) text(key string) string {
	value, _ := stringValue(o[key])
	return value
}

func validID(s string) bool {
	return s != "" && len(s) <= 512 && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == '\ufffd'
	}) < 0
}

// uniqueJSON rejects duplicate object keys and unbounded nesting. Both the
// relay and downstream client must agree on the call identity and input.
func uniqueJSON(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !jsonValue(decoder, 0) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

func jsonValue(d *json.Decoder, depth int) bool {
	if depth > 64 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for d.More() {
			keyToken, err := d.Token()
			key, ok := keyToken.(string)
			if err != nil || !ok || seen[key] || !jsonValue(d, depth+1) {
				return false
			}
			seen[key] = true
		}
	case json.Delim('['):
		for d.More() {
			if !jsonValue(d, depth+1) {
				return false
			}
		}
	default:
		return true
	}
	_, err = d.Token()
	return err == nil
}

func inputObject(raw []byte) (int, bool) {
	var obj map[string]json.RawMessage
	ok := uniqueJSON(raw) && json.Unmarshal(raw, &obj) == nil && obj != nil
	return len(obj), ok
}

type usage struct {
	input, output, creation, read int
	inputKnown, outputKnown       bool
}

// Merge cumulative usage fields across message_start and message_delta. Cache
// creation and reads are separate from Anthropic's uncached input_tokens.
func (u *usage) merge(raw []byte) bool {
	fields, ok := decodeObject(raw)
	if !ok {
		return false
	}
	for _, field := range []struct {
		name  string
		value *int
		known *bool
	}{
		{"input_tokens", &u.input, &u.inputKnown},
		{"output_tokens", &u.output, &u.outputKnown},
		{"cache_creation_input_tokens", &u.creation, nil},
		{"cache_read_input_tokens", &u.read, nil},
	} {
		if raw, exists := fields[field.name]; exists {
			if isNull(raw) && field.known == nil {
				continue
			}
			value, valid := number(raw)
			if !valid {
				return false
			}
			*field.value = value
			if field.known != nil {
				*field.known = true
			}
		}
	}
	return u.input <= math.MaxInt-u.creation && u.input+u.creation <= math.MaxInt-u.read
}

type block struct {
	kind        string
	initialArg  int
	delta       strings.Builder
	startedJSON bool
	signed      bool
}

type tracker struct {
	result     Result
	start      time.Time
	before     func(responses.Call) error
	pending    []responses.Call
	usage      usage
	started    bool
	finished   bool
	updated    bool
	finalUsage bool
	index      int
	active     *block
}

func (t *tracker) first(text bool) {
	t.result.HasText = t.result.HasText || text
	if t.result.FirstMS == 0 && len(t.pending) == 0 {
		t.result.FirstMS = elapsedMS(t.start)
	}
}

func (t *tracker) recordUsage(raw []byte) bool {
	if !t.usage.merge(raw) {
		return false
	}
	if t.usage.inputKnown && t.usage.outputKnown {
		t.result.Input = t.usage.input + t.usage.creation + t.usage.read
		t.result.Output = t.usage.output
		t.result.UsageKnown = true
	}
	return true
}

func (t *tracker) admit() bool {
	for _, call := range t.pending {
		if t.before == nil || t.before(call) != nil {
			return false
		}
		t.result.Calls = append(t.result.Calls, call)
	}
	if len(t.pending) != 0 && t.result.FirstMS == 0 {
		t.result.FirstMS = elapsedMS(t.start)
	}
	return true
}

func (t *tracker) startBlock(fields object, streamed bool) (*block, bool) {
	b := &block{kind: fields.text("type")}
	switch b.kind {
	case "text":
		text, ok := stringValue(fields["text"])
		if !ok {
			return nil, false
		}
		if strings.TrimSpace(text) != "" {
			t.first(true)
		}
	case "thinking":
		if _, ok := stringValue(fields["thinking"]); !ok {
			return nil, false
		}
		signature, ok := stringValue(fields["signature"])
		if !ok || !streamed && signature == "" {
			return nil, false
		}
		b.signed = signature != ""
	case "redacted_thinking":
		if fields.text("data") == "" {
			return nil, false
		}
	case "tool_use":
		id, name := fields.text("id"), fields.text("name")
		if !validID(id) || !validID(name) {
			return nil, false
		}
		var ok bool
		b.initialArg, ok = inputObject(fields["input"])
		if !ok {
			return nil, false
		}
		for _, call := range t.pending {
			if id == call.ID {
				return nil, false
			}
		}
		t.pending = append(t.pending, responses.Call{ID: id, Type: "tool_use", Name: name})
	default:
		return nil, false
	}
	return b, true
}

func (t *tracker) deltaBlock(fields object) bool {
	b := t.active
	switch fields.text("type") {
	case "text_delta":
		text, ok := stringValue(fields["text"])
		if b.kind != "text" || !ok {
			return false
		}
		if strings.TrimSpace(text) != "" {
			t.first(true)
		}
	case "thinking_delta":
		_, ok := stringValue(fields["thinking"])
		return b.kind == "thinking" && !b.signed && ok
	case "signature_delta":
		if b.kind != "thinking" || b.signed || fields.text("signature") == "" {
			return false
		}
		b.signed = true
	case "input_json_delta":
		value, ok := stringValue(fields["partial_json"])
		if b.kind != "tool_use" || b.initialArg != 0 || !ok || b.delta.Len()+len(value) > maxBuffered {
			return false
		}
		b.startedJSON = true
		b.delta.WriteString(value)
	case "citations_delta":
		citation, ok := decodeObject(fields["citation"])
		return b.kind == "text" && ok && citation.text("type") != ""
	default:
		return false
	}
	return true
}

func (b *block) complete() bool {
	if b.kind == "thinking" {
		return b.signed
	}
	if b.kind == "tool_use" && b.startedJSON && b.delta.Len() > 0 {
		_, valid := inputObject([]byte(b.delta.String()))
		return valid
	}
	return true
}

func (t *tracker) message(fields object) ([]json.RawMessage, bool) {
	var content []json.RawMessage
	if fields.text("type") != "message" || fields.text("role") != "assistant" ||
		!validID(fields.text("id")) || !validID(fields.text("model")) ||
		json.Unmarshal(fields["content"], &content) != nil || content == nil ||
		!isNull(fields["error"]) || !t.recordUsage(fields["usage"]) {
		return nil, false
	}
	return content, true
}

func (t *tracker) finish(reason string) bool {
	switch reason {
	case "end_turn", "max_tokens", "stop_sequence", "tool_use", "pause_turn", "refusal", "model_context_window_exceeded":
	default:
		return false
	}
	if (reason == "tool_use") != (len(t.pending) > 0) || t.finished && t.result.Finish != reason {
		return false
	}
	t.finished, t.result.Finish = true, reason
	return true
}

func (t *tracker) buffered(fields object) bool {
	content, ok := t.message(fields)
	if !ok || len(content) > 4096 || !t.result.UsageKnown {
		return false
	}
	for _, raw := range content {
		item, ok := decodeObject(raw)
		if !ok {
			return false
		}
		if _, ok := t.startBlock(item, false); !ok {
			return false
		}
	}
	return t.finish(fields.text("stop_reason"))
}

func (t *tracker) event(raw []byte, name string) (terminal, valid bool) {
	fields, ok := decodeObject(raw)
	if !ok || !uniqueJSON(raw) || !isNull(fields["error"]) {
		return false, false
	}
	kind := fields.text("type")
	if kind == "" || kind != name {
		return false, false
	}
	// These structural fields may only occur at their documented locations.
	if (kind != "message_start" && fields["message"] != nil) ||
		(kind != "content_block_start" && fields["content_block"] != nil) ||
		(kind != "content_block_delta" && kind != "message_delta" && fields["delta"] != nil) {
		return false, false
	}
	switch kind {
	case "ping":
		return false, true
	case "message_start":
		message, ok := decodeObject(fields["message"])
		if !ok || t.started {
			return false, false
		}
		content, ok := t.message(message)
		if !ok || len(content) != 0 || !isNull(message["stop_reason"]) || !t.usage.inputKnown {
			return false, false
		}
		t.started = true
		return false, true
	case "content_block_start":
		index, ok := number(fields["index"])
		if !t.started || t.updated || !ok || index != t.index || t.active != nil || index >= 4096 {
			return false, false
		}
		item, ok := decodeObject(fields["content_block"])
		if !ok {
			return false, false
		}
		t.active, ok = t.startBlock(item, true)
		return false, ok
	case "content_block_delta", "content_block_stop":
		index, ok := number(fields["index"])
		if t.active == nil || !ok || index != t.index {
			return false, false
		}
		if kind == "content_block_stop" {
			if !t.active.complete() {
				return false, false
			}
			t.index++
			t.active = nil
			return false, true
		}
		delta, ok := decodeObject(fields["delta"])
		return false, ok && t.deltaBlock(delta)
	case "message_delta":
		if !t.started || t.active != nil {
			return false, false
		}
		delta, ok := decodeObject(fields["delta"])
		if !ok || !t.recordUsage(fields["usage"]) {
			return false, false
		}
		usage, _ := decodeObject(fields["usage"])
		if _, ok := number(usage["output_tokens"]); ok {
			t.finalUsage = true
		}
		if !isNull(delta["stop_reason"]) && !t.finish(delta.text("stop_reason")) {
			return false, false
		}
		t.updated = true
		return false, true
	case "message_stop":
		valid := t.started && t.active == nil && t.updated && t.finished && t.finalUsage && t.result.UsageKnown
		return valid, valid
	default:
		return false, false
	}
}
