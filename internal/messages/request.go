package messages

import (
	"bytes"
	"encoding/json"
)

// ValidControls prevents Go's case-insensitive struct decoder and a
// case-sensitive provider from disagreeing about message and tool identity.
// Tool arguments, schema properties and metadata may use arbitrary names.
func ValidControls(raw []byte) bool {
	fields, ok := decodeObject(raw)
	if !ok || !uniqueJSON(raw) {
		return false
	}
	return validObjects(fields["messages"], true) && validObjects(fields["tools"], false) && validContent(fields["system"])
}

func validContent(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] == '"' {
		return true
	}
	return validObjects(raw, true)
}

func validObjects(raw []byte, content bool) bool {
	if len(raw) == 0 {
		return true
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return false
	}
	for _, item := range items {
		fields, ok := decodeObject(item)
		if !ok || content && !validContent(fields["content"]) {
			return false
		}
	}
	return true
}
