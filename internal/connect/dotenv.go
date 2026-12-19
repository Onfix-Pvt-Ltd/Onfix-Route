// Package connect manages a limited, reversible app connection in a dotenv file.
package connect

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var fields = [...]string{"OPENAI_BASE_URL", "OPENAI_API_KEY", "OPENAI_MODEL"}

var assignment = regexp.MustCompile(`^[ \t]*(?:export[ \t]+)?([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*`)

type line struct {
	text string
	end  string
	name string
	// Preserve formatting and inline comments on edited assignments.
	prefix string
	suffix string
}

type document struct {
	bom   string
	lines []line
}

func (d document) bytes() []byte {
	var b strings.Builder
	b.WriteString(d.bom)
	for _, l := range d.lines {
		b.WriteString(l.text)
		b.WriteString(l.end)
	}
	return []byte(b.String())
}

func (d document) positions(name string) []int {
	var positions []int
	for i, l := range d.lines {
		if l.name == name {
			positions = append(positions, i)
		}
	}
	return positions
}

func (d document) newline() string {
	for _, l := range d.lines {
		if l.end != "" {
			return l.end
		}
	}
	return "\n"
}

func parse(data []byte) (document, error) {
	var d document
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return d, errors.New("dotenv must be valid UTF-8 text")
	}
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) {
		d.bom = "\xef\xbb\xbf"
		data = data[3:]
	}
	for len(data) > 0 {
		raw, rest, hasNewline := bytes.Cut(data, []byte("\n"))
		l := line{text: string(raw)}
		if hasNewline {
			l.end = "\n"
			if strings.HasSuffix(l.text, "\r") {
				l.text = strings.TrimSuffix(l.text, "\r")
				l.end = "\r\n"
			}
		}
		if strings.Contains(l.text, "\r") {
			return d, fmt.Errorf("unsupported line ending at dotenv line %d", len(d.lines)+1)
		}
		if err := parseLine(&l); err != nil {
			return d, fmt.Errorf("unsupported or malformed assignment at dotenv line %d", len(d.lines)+1)
		}
		d.lines = append(d.lines, l)
		data = rest
	}
	return d, nil
}

func parseLine(l *line) error {
	stripped := strings.TrimSpace(l.text)
	if stripped == "" || strings.HasPrefix(stripped, "#") {
		return nil
	}
	match := assignment.FindStringSubmatchIndex(l.text)
	if match == nil {
		return errors.New("expected assignment")
	}
	l.name = l.text[match[2]:match[3]]
	l.prefix = l.text[:match[1]]
	value := l.text[match[1]:]
	// Dotenv syntax varies across clients. Accept ordinary single-line
	// assignments and reject ambiguous multiline values and continuations.
	i := len(value)
	if len(value) > 0 && (value[0] == '\'' || value[0] == '"') {
		quote := value[0]
		closed := false
		for j := 1; j < len(value); j++ {
			if value[j] == '\\' {
				if quote == '"' {
					j++
					continue
				}
				// Some dotenv readers interpret escapes inside single
				// quotes and others treat them as literal text.
				if j+1 < len(value) && value[j+1] == '\'' {
					return errors.New("ambiguous escaped quote")
				}
			}
			if value[j] == quote {
				i = j + 1
				closed = true
				break
			}
		}
		if !closed {
			return errors.New("unclosed quote")
		}
		tail := strings.TrimLeft(value[i:], " \t")
		if tail != "" && !strings.HasPrefix(tail, "#") {
			return errors.New("unexpected content after quote")
		}
	} else {
		for j, ch := range value {
			if ch == '#' && (j == 0 || value[j-1] == ' ' || value[j-1] == '\t') {
				i = j
				break
			}
		}
		i = len(strings.TrimRight(value[:i], " \t"))
		if strings.HasSuffix(value[:i], "\\") {
			return errors.New("line continuation")
		}
	}
	l.suffix = value[i:]
	// If the assignment had a comment immediately after an empty value,
	// keep the comment separated from the replacement value.
	if strings.HasPrefix(l.suffix, "#") {
		l.suffix = " " + l.suffix
	}
	return nil
}
