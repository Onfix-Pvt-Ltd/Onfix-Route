package codingtools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llmr.local/internal/terminal"
)

// Run the actual project checker against evolving files. The agents are
// deliberately deterministic. No installed vendor tool or login is used.
func TestLoopProjectCheck(t *testing.T) {
	p := pairFixture(t)
	const original = "start <= otherEnd"
	const fixed = "start < otherEnd"
	filename := filepath.Join(p.project, "availability.txt")
	if err := os.WriteFile(filename, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	plan := LoopPlan{Lead: "claude", Task: "Allow back-to-back reservations.", Rounds: 2, Check: `if ((Get-Content -LiteralPath 'availability.txt' -Raw) -ne 'start < otherEnd') {Write-Output 'private-failure-detail'; exit 7}`}
	var tools []string
	localFailures := 0
	r := loopRunner{
		valid: func() bool { return true },
		account: func(ctx context.Context) error {
			if !p.inspect(ctx, false).Ready {
				return errAccount
			}
			return nil
		},
		emit: func(e LoopEvent) {
			if e.Output != "" {
				if e.Phase != "check" || e.State != "failed" || !strings.Contains(e.Output, "private-failure-detail") {
					t.Fatal(e)
				}
				localFailures++
			}
		},
		check: func(ctx context.Context, check string) (terminal.Result, string) {
			var text strings.Builder
			result := terminal.Run(ctx, p.project, check, func(s string) { text.WriteString(s) })
			return result, text.String()
		},
		turn: func(_ context.Context, tool string, a assignment, _ func() bool) (Report, error) {
			tools = append(tools, tool)
			if strings.Contains(a.prompt(), "private-failure-detail") {
				t.Fatal("shared local output")
			}
			if tool == "claude" {
				if a.Round == 2 {
					if !strings.Contains(a.Check, "exit 7") || a.Handoff != "Use a strict boundary." {
						t.Fatal("lost feedback")
					}
					if err := os.WriteFile(filename, []byte(fixed), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return Report{"ready", "Check boundary"}, nil
			}
			saved, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			if string(saved) != fixed {
				return Report{"changes", "Use a strict boundary."}, nil
			}
			return Report{"approved", "Adjacent slots now pass."}, nil
		},
	}
	got := r.run(t.Context(), plan)
	if got.State != "complete" || localFailures != 1 || strings.Join(tools, ",") != "claude,codex,claude,codex" {
		t.Fatal(got, tools, localFailures)
	}
}
