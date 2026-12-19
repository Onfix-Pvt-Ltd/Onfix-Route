package terminal

import (
	"bufio"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Decode incrementally so split UTF-8 and terminal escape sequences cannot
// corrupt the display. The limit counts emitted UTF-8 bytes across all chunks.
func streamOutput(src io.Reader, emit func(string)) bool {
	reader := bufio.NewReader(src)
	var block strings.Builder
	var escape rune
	used := 0
	truncated := false
	for {
		r, _, err := reader.ReadRune()
		if err != nil {
			break
		}
		switch escape {
		case 0:
			switch {
			case r == '\x1b':
				escape = 'E'
			case r == '\u009b':
				escape = '['
			case r == '\u009d':
				escape = ']'
			case r == '\n' || r == '\r' || r == '\t' || (!unicode.IsControl(r) && !unicode.Is(unicode.Bidi_Control, r)):
				if used+utf8.RuneLen(r) > maxOutput {
					truncated = true
				}
				if !truncated {
					block.WriteRune(r)
					used += utf8.RuneLen(r)
				}
			}
		case 'E':
			switch r {
			case '[':
				escape = '['
			case ']', 'P', '^', '_', 'X':
				escape = ']'
			default:
				escape = 0
			}
		case '[':
			if r >= '@' && r <= '~' {
				escape = 0
			}
		case ']':
			switch r {
			case '\a', '\u009c':
				escape = 0
			case '\x1b':
				escape = 'S'
			}
		case 'S':
			escape = ']'
			if r == '\\' {
				escape = 0
			}
		}
		if (reader.Buffered() == 0 || truncated) && block.Len() > 0 {
			if emit != nil {
				emit(block.String())
			}
			block.Reset()
		}
		if truncated {
			io.Copy(io.Discard, reader)
			break
		}
	}
	if emit != nil && block.Len() > 0 {
		emit(block.String())
	}
	return truncated
}
