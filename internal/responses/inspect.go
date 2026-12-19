package responses

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"time"
	"unicode"
)

type wireItem struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Arguments string `json:"arguments"`
	Input     string `json:"input"`
	Content   []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
}

// Some server-side tools have an item ID and no client call ID. Only known
// server-side tool types can omit call_id. An unfamiliar call type must
// provide a client call ID and pass the same admission gate.
func (item wireItem) call() (Call, bool, error) {
	name := item.Name
	if item.Namespace != "" {
		name = item.Namespace + "." + name
	}
	if item.CallID != "" {
		if !validIdentifier(item.CallID) || (name != "" && !validIdentifier(name)) {
			return Call{}, false, errInvalid
		}
		if (item.Type == "function_call" || item.Type == "custom_tool_call") && item.Name == "" {
			return Call{}, false, errInvalid
		}
		if !strings.HasSuffix(item.Type, "_call") || !validIdentifier(item.Type) {
			return Call{}, false, errInvalid
		}
		return Call{ID: item.CallID, Type: item.Type, Name: name}, true, nil
	}
	if strings.HasSuffix(item.Type, "_call") {
		switch item.Type {
		case "web_search_call", "file_search_call", "code_interpreter_call", "image_generation_call", "mcp_call":
			return Call{}, false, nil
		default:
			return Call{}, false, errInvalid
		}
	}
	return Call{}, false, nil
}

type wireResponse struct {
	ID     string          `json:"id"`
	Status string          `json:"status"`
	Output []wireItem      `json:"output"`
	Error  json.RawMessage `json:"error"`
	Usage  *struct {
		Input  *int `json:"input_tokens"`
		Output *int `json:"output_tokens"`
	} `json:"usage"`
}

type wireEvent struct {
	Type        string          `json:"type"`
	Response    *wireResponse   `json:"response"`
	Item        *wireItem       `json:"item"`
	OutputIndex *int            `json:"output_index"`
	ItemID      string          `json:"item_id"`
	CallID      string          `json:"call_id"`
	Delta       json.RawMessage `json:"delta"`
	Text        string          `json:"text"`
	Arguments   string          `json:"arguments"`
	Input       string          `json:"input"`
	Refusal     string          `json:"refusal"`
	Error       json.RawMessage `json:"error"`
}

type itemState struct {
	id, kind, callID       string
	name, namespace        string
	arguments, input       string
	added, done, deltaDone bool
}

type tracker struct {
	result Result
	before func(Call) error
	start  time.Time
	slots  map[int]*itemState
	items  map[string]int
	calls  map[string]int
}

func newTracker(before func(Call) error, start time.Time) *tracker {
	return &tracker{
		before: before, start: start, slots: make(map[int]*itemState),
		items: make(map[string]int), calls: make(map[string]int),
	}
}

func validIdentifier(s string) bool {
	return s != "" && len(s) <= 512 && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == '\ufffd'
	}) < 0
}

func (t *tracker) responseID(id string) error {
	if !validIdentifier(id) || (t.result.ResponseID != "" && t.result.ResponseID != id) {
		return errInvalid
	}
	t.result.ResponseID = id
	return nil
}

func (t *tracker) usage(r wireResponse) {
	if r.Usage != nil && r.Usage.Input != nil && r.Usage.Output != nil &&
		*r.Usage.Input >= 0 && *r.Usage.Output >= 0 {
		t.result.UsageKnown = true
		t.result.Input, t.result.Output = *r.Usage.Input, *r.Usage.Output
	}
}

func (t *tracker) first(useful, text bool) {
	t.result.HasText = t.result.HasText || text
	if useful && t.result.FirstMS == 0 {
		t.result.FirstMS = max(0.001, float64(time.Since(t.start).Nanoseconds())/1e6)
	}
}

func (t *tracker) inspectItem(item wireItem, index int, phase string) error {
	if index < 0 || index >= maxItems || !validIdentifier(item.ID) || !validIdentifier(item.Type) {
		return errInvalid
	}
	slot := t.slots[index]
	if slot == nil {
		slot = &itemState{id: item.ID, kind: item.Type, callID: item.CallID, name: item.Name, namespace: item.Namespace}
		if previous, ok := t.items[item.ID]; ok && previous != index {
			return errInvalid
		}
		t.items[item.ID] = index
		t.slots[index] = slot
	} else if slot.id != item.ID || slot.kind != item.Type || slot.callID != item.CallID ||
		slot.name != item.Name || slot.namespace != item.Namespace {
		return errInvalid
	}
	switch phase {
	case "added":
		if slot.added || slot.done {
			return errInvalid
		}
		slot.added = true
	case "done":
		if slot.done {
			return errInvalid
		}
		slot.done = true
		slot.arguments, slot.input = item.Arguments, item.Input
	case "terminal":
		if slot.done && (slot.arguments != item.Arguments || slot.input != item.Input) {
			return errInvalid
		}
	}

	call, actionable, err := item.call()
	if err != nil {
		return err
	}
	if actionable {
		if prior, ok := t.calls[call.ID]; ok {
			if prior != index {
				return errInvalid
			}
		} else {
			if t.before == nil || t.before(call) != nil {
				return errBlocked
			}
			t.calls[call.ID] = index
			t.result.Calls = append(t.result.Calls, call)
		}
		if phase == "done" || phase == "terminal" {
			usable := true
			if item.Type == "function_call" {
				usable = json.Valid([]byte(item.Arguments))
			} else if item.Type == "custom_tool_call" {
				usable = item.Input != ""
			}
			t.first(usable, false)
		}
	}
	for _, part := range item.Content {
		text := part.Type == "output_text" && strings.TrimSpace(part.Text) != ""
		t.first(text || part.Type == "refusal" && part.Refusal != "", text)
	}
	return nil
}

func (t *tracker) snapshot(r wireResponse, phase string) error {
	if err := t.responseID(r.ID); err != nil {
		return err
	}
	if len(r.Error) != 0 && !bytes.Equal(r.Error, []byte("null")) {
		return errFailed
	}
	for i, item := range r.Output {
		if err := t.inspectItem(item, i, phase); err != nil {
			return err
		}
	}
	return nil
}

func (t *tracker) terminal(r wireResponse) error {
	if err := t.responseID(r.ID); err != nil {
		return err
	}
	t.usage(r)
	switch r.Status {
	case "failed", "cancelled":
		return errFailed
	case "incomplete":
		t.result.Finish = "incomplete"
		return errIncomplete
	case "completed":
	default:
		return errInvalid
	}
	if (len(r.Error) != 0 && !bytes.Equal(r.Error, []byte("null"))) || r.Output == nil {
		return errInvalid
	}
	if err := t.snapshot(r, "terminal"); err != nil {
		return err
	}
	// A call exposed during the stream must be represented in terminal
	// output. Otherwise the client cannot know its final state.
	for _, index := range t.calls {
		if index >= len(r.Output) {
			return errInvalid
		}
	}
	t.result.Finish = "stop"
	if len(t.result.Calls) != 0 {
		t.result.Finish = "tool_calls"
	}
	return nil
}

// An argument or custom input delta must refer to an already admitted item.
// Deltas without a preceding identifiable item cannot safely be exposed.
func (t *tracker) inspectDelta(event wireEvent) error {
	if event.OutputIndex == nil || event.ItemID == "" {
		return errInvalid
	}
	slot := t.slots[*event.OutputIndex]
	if slot == nil || slot.id != event.ItemID || slot.callID == "" || slot.done || slot.deltaDone {
		return errInvalid
	}
	if event.CallID != "" && event.CallID != slot.callID {
		return errInvalid
	}
	if strings.HasPrefix(event.Type, "response.function_call_arguments.") && slot.kind != "function_call" ||
		strings.HasPrefix(event.Type, "response.custom_tool_call_input.") && slot.kind != "custom_tool_call" {
		return errInvalid
	}
	if event.Type == "response.function_call_arguments.done" {
		slot.deltaDone = true
		t.first(json.Valid([]byte(event.Arguments)), false)
	}
	if event.Type == "response.custom_tool_call_input.done" {
		slot.deltaDone = true
		t.first(event.Input != "", false)
	}
	return nil
}

func (t *tracker) inspectEvent(data []byte, eventName string) (bool, error) {
	var event wireEvent
	if !uniqueJSON(data, true) || json.Unmarshal(data, &event) != nil || event.Type == "" ||
		(eventName != "" && eventName != event.Type) {
		return false, errInvalid
	}
	if len(event.Error) != 0 && !bytes.Equal(event.Error, []byte("null")) {
		return false, errFailed
	}
	switch event.Type {
	case "response.completed", "response.failed", "response.incomplete", "response.cancelled":
		if event.Response == nil || event.Item != nil || event.CallID != "" || "response."+event.Response.Status != event.Type {
			return false, errInvalid
		}
		return true, t.terminal(*event.Response)
	case "error":
		return false, errFailed
	case "response.output_item.added", "response.output_item.done":
		if event.Item == nil || event.Response != nil || event.OutputIndex == nil ||
			(event.CallID != "" && event.CallID != event.Item.CallID) ||
			(event.ItemID != "" && event.ItemID != event.Item.ID) {
			return false, errInvalid
		}
		phase := strings.TrimPrefix(event.Type, "response.output_item.")
		return false, t.inspectItem(*event.Item, *event.OutputIndex, phase)
	case "response.function_call_arguments.delta", "response.function_call_arguments.done",
		"response.custom_tool_call_input.delta", "response.custom_tool_call_input.done":
		if event.Item != nil || event.Response != nil {
			return false, errInvalid
		}
		return false, t.inspectDelta(event)
	}
	if event.Item != nil || event.CallID != "" {
		// A call in an unexpected event location cannot bypass admission.
		return false, errInvalid
	}
	if event.Response != nil {
		if err := t.snapshot(*event.Response, "snapshot"); err != nil {
			return false, err
		}
	}
	switch event.Type {
	case "response.output_text.delta", "response.refusal.delta":
		var value string
		if json.Unmarshal(event.Delta, &value) != nil {
			return false, errInvalid
		}
		useful := strings.TrimSpace(value) != ""
		t.first(useful, useful && event.Type == "response.output_text.delta")
	case "response.output_text.done":
		text := strings.TrimSpace(event.Text) != ""
		t.first(text, text)
	case "response.refusal.done":
		t.first(event.Refusal != "", false)
	}
	return false, nil
}

// The same frame is parsed by both the gateway and Codex. Reject duplicate
// JSON object keys and excessive nesting to avoid parser disagreement about
// the identity and location of an actionable call.
func uniqueJSON(data []byte, foldKeys bool) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if !jsonValue(decoder, 0, foldKeys) {
		return false
	}
	_, err := decoder.Token()
	return err == io.EOF
}

func jsonValue(decoder *json.Decoder, depth int, foldKeys bool) bool {
	if depth > 64 {
		return false
	}
	tok, err := decoder.Token()
	if err != nil {
		return false
	}
	switch tok {
	case json.Delim('{'):
		keys := make(map[string]bool)
		for decoder.More() {
			token, err := decoder.Token()
			key, ok := token.(string)
			// encoding/json matches struct keys case-insensitively.
			canonical := key
			if foldKeys {
				canonical = strings.ToLower(key)
			}
			if err != nil || !ok || keys[canonical] {
				return false
			}
			keys[canonical] = true
			if !jsonValue(decoder, depth+1, foldKeys) {
				return false
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if !jsonValue(decoder, depth+1, foldKeys) {
				return false
			}
		}
	default:
		return true
	}
	_, err = decoder.Token()
	return err == nil
}
