// Package strictjson checks bounded local evidence before decoding it into a
// report. Do not include user-entered field names or values in error messages.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

func Decode(data []byte, out any) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8")
	}
	keys := json.NewDecoder(bytes.NewReader(data))
	keys.UseNumber()
	if err := check(keys, 0); err != nil {
		return err
	}
	if _, err := keys.Token(); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

func check(d *json.Decoder, depth int) error {
	if depth > 20 {
		return errors.New("document nesting exceeds limit")
	}
	token, err := d.Token()
	if err != nil {
		return errors.New("invalid document JSON")
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if delim != '[' && delim != '{' {
		return errors.New("invalid document JSON")
	}
	seen := map[string]bool{}
	for d.More() {
		if delim == '{' {
			key, err := d.Token()
			name, ok := key.(string)
			if err != nil || !ok || seen[strings.ToLower(name)] {
				return errors.New("document contains an invalid or duplicate field")
			}
			seen[strings.ToLower(name)] = true
		}
		if err := check(d, depth+1); err != nil {
			return err
		}
	}
	if _, err := d.Token(); err != nil {
		return errors.New("invalid document JSON")
	}
	return nil
}
