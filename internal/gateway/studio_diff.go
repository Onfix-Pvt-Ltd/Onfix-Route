package gateway

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

type reviewLine struct {
	Kind string `json:"kind"`
	Old  int    `json:"old"`
	New  int    `json:"new"`
	Text string `json:"text"`
}

func reviewLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// Expose every changed line. Collapse long identical regions to a short note
// with three lines of context on either side. Bound both the comparison work
// and the number of DOM rows a single review can create.
func reviewDiff(before, after string) (object, error) {
	return compareLines(before, after, true)
}

// File lists need the same line counts as the expanded diff, but should
// never build or store the source rows of all changed files at once.
func compareLines(before, after string, detail bool) (object, error) {
	tooLarge := errors.New("This change is too large to review safely. Split it into smaller edits.")
	if strings.Count(before, "\n")+strings.Count(after, "\n") > 100000 {
		return nil, tooLarge
	}
	a, b := reviewLines(before), reviewLines(after)
	out := []reviewLine{}
	rows := 0
	old, next, added, removed := 0, 0, 0, 0
	emit := func(kind string) {
		var row reviewLine
		row.Kind = kind
		if kind != "add" {
			row.Text = a[old]
			old++
			row.Old = old
		}
		if kind != "remove" {
			row.Text = b[next]
			next++
			row.New = next
		}
		if kind == "add" {
			added++
		} else if kind == "remove" {
			removed++
		}
		rows++
		if !detail || rows > 8000 {
			return
		}
		if text, ok := strings.CutSuffix(row.Text, "\n"); ok {
			row.Text = text
		} else {
			row.Text += "  ⟨no final newline⟩"
		}
		// Make directional overrides and invisible format characters legible
		// in review. The stored text stays byte-for-byte separate from this view.
		if strings.ContainsFunc(row.Text, reviewControl) {
			var visible strings.Builder
			for _, ch := range row.Text {
				if reviewControl(ch) {
					fmt.Fprintf(&visible, "⟨U+%04X⟩", ch)
				} else {
					visible.WriteRune(ch)
				}
			}
			row.Text = visible.String()
		}
		out = append(out, row)
	}
	same := func(count int) {
		if count > 7 {
			for range 3 {
				emit("same")
			}
			skipped := count - 6
			old += skipped
			next += skipped
			rows++
			if detail && rows <= 8000 {
				out = append(out, reviewLine{Kind: "gap", Text: strconv.Itoa(skipped) + " unchanged lines"})
			}
			count = 3
		}
		for range count {
			emit("same")
		}
	}
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		start++
	}
	same(start)
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	n, m := endA-start, endB-start
	if n > 0 && m > 0 && n <= 2000000/m {
		stride := m + 1
		// n*m is capped above, so the longest possible match is at
		// most 1,414 lines. Keep repeated file comparisons inexpensive.
		lcs := make([]uint16, (n+1)*stride)
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				k := i*stride + j
				if a[start+i] == b[start+j] {
					lcs[k] = 1 + lcs[k+stride+1]
				} else {
					lcs[k] = max(lcs[k+1], lcs[k+stride])
				}
			}
		}
		for old < endA && next < endB {
			k := (old-start)*stride + next - start
			if a[old] == b[next] {
				count := 1
				for old+count < endA && next+count < endB && a[old+count] == b[next+count] {
					count++
				}
				same(count)
			} else if lcs[k+stride] >= lcs[k+1] {
				emit("remove")
			} else {
				emit("add")
			}
		}
	}
	// On very large disjoint edits prefer a complete replacement block over
	// an unbounded alignment search or a misleading truncated patch.
	for old < endA {
		emit("remove")
	}
	for next < endB {
		emit("add")
	}
	same(len(a) - endA)
	if rows > 8000 {
		return nil, tooLarge
	}
	return object{"added": added, "removed": removed, "diff": out}, nil
}

func reviewControl(r rune) bool {
	return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
}
