// Package providermedia checks the framing of provider responses before they
// reach the protocol-specific parsers.
package providermedia

import (
	"bufio"
	"bytes"
	"io"
	"mime"
	"net/http"
	"strings"
)

type Format int

const (
	unknown Format = iota
	JSON
	SSE
	other
)

const maxProbe = 4096

var bom = []byte{0xef, 0xbb, 0xbf}

// Prepare checks whether the response can use the requested framing. Missing,
// generic, or malformed media declarations require a bounded body probe. An
// explicit conflicting media type is rejected without reading the body.
// Probed bytes remain in res.Body even on rejection. Successful parsing may
// ignore one leading UTF-8 BOM, but otherwise reads the original payload. This
// only selects a parser; the caller must still validate the status and body.
func Prepare(res *http.Response, expected Format) bool {
	declared, fallback := declaration(res.Header.Values("Content-Type"))
	if declared != unknown && declared != expected {
		return false
	}
	if res.Body == nil {
		return false
	}
	body, ok := res.Body.(*preparedBody)
	if !ok {
		body = &preparedBody{reader: bufio.NewReaderSize(res.Body, maxProbe), Closer: res.Body}
		res.Body = body
	}
	if fallback && body.prepared != expected && probe(body.reader) != expected {
		return false
	}
	// A correct declaration does not cause any body read here. BOM handling
	// occurs when the parser first reads, and preparing twice is harmless.
	body.prepared = expected
	return true
}

type preparedBody struct {
	reader *bufio.Reader
	io.Closer
	prepared Format
	started  bool
}

func (b *preparedBody) Read(p []byte) (int, error) {
	if !b.started && len(p) != 0 && b.prepared != unknown {
		b.started = true
		if prefix, _ := b.reader.Peek(1); len(prefix) > 0 && prefix[0] == bom[0] {
			if prefix, _ := b.reader.Peek(len(bom)); bytes.Equal(prefix, bom) {
				_, _ = b.reader.Discard(len(bom))
			}
		}
	}
	return b.reader.Read(p)
}

func mediaFormat(media string) Format {
	switch media {
	case "application/json":
		return JSON
	case "text/event-stream":
		return SSE
	case "", "text/plain", "application/octet-stream":
		return unknown
	}
	return other
}

func declaration(values []string) (Format, bool) {
	var declared Format
	fallback := len(values) == 0
	for _, value := range values {
		// A normal parameter may include a quoted comma. Parse the complete
		// value first and inspect joined declarations only if parsing fails.
		media, _, err := mime.ParseMediaType(value)
		parts := []string{value}
		if err != nil {
			parts = strings.Split(value, ",")
			fallback = true
		}
		for _, part := range parts {
			if err != nil {
				media, _, _ = mime.ParseMediaType(part)
				if media == "" {
					// Recover an explicit type even when its parameters
					// or separators are invalid. Truly unparseable types
					// remain ambiguous and must be probed.
					fields := strings.FieldsFunc(part, func(r rune) bool { return r == ';' || r == ' ' || r == '\t' })
					if len(fields) > 0 {
						media, _, _ = mime.ParseMediaType(fields[0])
					}
				}
			}
			if !strings.Contains(media, "/") {
				media = ""
				fallback = true
			}
			kind := mediaFormat(media)
			if kind == unknown {
				fallback = true
				continue
			}
			if kind == other || declared != unknown && declared != kind {
				return other, false
			}
			declared = kind
		}
	}
	return declared, fallback
}

// The probe needs only the first object or SSE field prefix. Peek gradually so
// even a small live heartbeat can select the parser as soon as it arrives.
func probe(reader *bufio.Reader) Format {
	index := 0
	first, _ := reader.Peek(1)
	if len(first) > 0 && first[0] == bom[0] {
		prefix, _ := reader.Peek(len(bom))
		if !bytes.Equal(prefix, bom) {
			return unknown
		}
		index = len(bom)
	}
	horizontalSpace := false
	for index < maxProbe {
		prefix, _ := reader.Peek(index + 1)
		if len(prefix) <= index {
			return unknown
		}
		switch prefix[index] {
		case ' ', '\t':
			horizontalSpace = true
		case '\r', '\n':
		case '{':
			return JSON
		default:
			if horizontalSpace {
				return unknown
			}
			for _, field := range []string{":", "data:", "event:", "id:", "retry:"} {
				if index+len(field) > maxProbe || prefix[index] != field[0] {
					continue
				}
				prefix, _ = reader.Peek(index + len(field))
				if bytes.HasPrefix(prefix[index:], []byte(field)) {
					return SSE
				}
			}
			return unknown
		}
		index++
	}
	return unknown
}

// SplitSSELine preserves the SSE line terminators, including bare CR. An
// incomplete line is distinguishable from one with its required delimiter.
func SplitSSELine(data []byte, eof bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		end := i + 1
		if data[i] == '\r' {
			if end == len(data) && !eof {
				return 0, nil, nil
			}
			if end < len(data) && data[end] == '\n' {
				end++
			}
		}
		return end, data[:end], nil
	}
	if eof && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
