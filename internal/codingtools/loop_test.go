package codingtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"llmr.local/internal/terminal"
)

func TestLoopSameTaskHandoffs(t *testing.T) {
	for _, lead := range []string{"codex", "claude"} {
		t.Run(lead, func(t *testing.T) {
			p := LoopPlan{Lead: lead, Task: "Fix UI focus and optimize lookup", Rounds: 3, Check: "node --test"}
			var calls []string
			var progress []LoopEvent
			probes, checks := 0, 0
			r := loopRunner{
				valid:   func() bool { return true },
				account: func(context.Context) error { probes++; return nil },
				emit:    func(e LoopEvent) { progress = append(progress, e) },
				check: func(_ context.Context, cmd string) (terminal.Result, string) {
					checks++
					if cmd != p.Check || len(calls) != checks*2-1 {
						t.Fatal("changed or out-of-order check")
					}
					if checks == 1 {
						return terminal.Result{State: "failed", ExitCode: 2}, "private log"
					}
					return terminal.Result{State: "completed"}, ""
				},
				turn: func(_ context.Context, tool string, a assignment, _ func() bool) (Report, error) {
					i := len(calls)
					calls = append(calls, tool)
					if a.Task != p.Task || a.Round != i/2+1 || probes != i+1 || a.Partner == tool ||
						strings.Contains(a.prompt(), "private log") || strings.Contains(a.prompt(), p.Check) {
						t.Fatalf("bad assignment %+v", a)
					}
					if i%2 == 0 {
						if a.Role != "implement" || tool != p.Lead || a.Partner != p.Reviewer() {
							t.Fatal(a)
						}
						if i == 2 && (a.Handoff != "Focus lost in dialog" || !strings.Contains(a.Check, "exit 2")) {
							t.Fatal(a)
						}
						return Report{"ready", fmt.Sprintf("Edit %d", a.Round)}, nil
					}
					if a.Role != "review" || tool != p.Reviewer() || a.Partner != p.Lead || a.Handoff != fmt.Sprintf("Edit %d", a.Round) {
						t.Fatal(a)
					}
					if i == 1 {
						return Report{"changes", "Focus lost in dialog"}, nil
					}
					return Report{"approved", "Confirmed focus restored"}, nil
				},
			}
			got := r.run(t.Context(), p)
			if got.State != "complete" || got.Round != 2 || probes != 4 || checks != 2 || len(progress) != 20 || progress[5].Output != "private log" {
				t.Fatalf("%+v %v %+v", got, calls, progress)
			}
		})
	}
}

func TestLoopStops(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		turns       int
	}{
		{"approved without check", "reviewed", 2}, {"check veto", "limit", 4}, {"limit", "limit", 4}, {"unchanged", "stalled", 4},
		{"blocked implementer", "blocked", 1}, {"blocked reviewer", "blocked", 2}, {"changed account", "failed", 1}, {"CLI stopped", "failed", 1},
		{"cancel", "failed", 1}, {"invalidated", "failed", 1}, {"unexpected", "failed", 1}, {"check timeout", "blocked", 1}, {"deadline", "timeout", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := LoopPlan{Lead: "claude", Task: "Task", Rounds: 2}
			turns := 0
			live := true
			r := loopRunner{valid: func() bool { return live }, emit: func(LoopEvent) {},
				account: func(context.Context) error {
					if tc.name == "changed account" && turns > 0 {
						return errors.New("API key")
					}
					return nil
				},
				check: func(context.Context, string) (terminal.Result, string) {
					if tc.name == "check timeout" {
						return terminal.Result{State: "timeout"}, ""
					}
					return terminal.Result{State: "failed", ExitCode: 1}, ""
				},
				turn: func(_ context.Context, tool string, a assignment, _ func() bool) (Report, error) {
					turns++
					if tool == "claude" {
						switch tc.name {
						case "blocked implementer":
							return Report{"blocked", "need info"}, nil
						case "unexpected":
							return Report{"approved", "done"}, nil
						case "CLI stopped":
							return Report{}, errTurn
						case "invalidated":
							live = false
						case "cancel":
							cancel()
						}
						return Report{"ready", "save"}, nil
					}
					switch tc.name {
					case "blocked reviewer":
						return Report{"blocked", "ask"}, nil
					case "limit", "unchanged":
						return Report{"changes", "fix"}, nil
					}
					return Report{"approved", "ok"}, nil
				},
			}
			switch tc.name {
			case "check veto", "check timeout":
				p.Check = "exit 1"
			case "unchanged":
				p.Rounds = 4
			case "deadline":
				var stop context.CancelFunc
				ctx, stop = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer stop()
			}
			got := r.run(ctx, p)
			if got.State != tc.state || turns != tc.turns {
				t.Errorf("result=%+v turns=%d", got, turns)
			}
		})
	}
}

func TestLoopNeedsNoPlugin(t *testing.T) {
	p := pairFixture(t)
	p.node = command{}
	orig := p.run
	p.run = func(ctx context.Context, c command, args []string, dir string, env []string) (string, string, bool) {
		if args[0] == "plugin" {
			t.Error("unexpected plugin probe")
		}
		return orig(ctx, c, args, dir, env)
	}
	if s := p.inspect(t.Context(), false); !s.Ready || s.Plugin != "" || s.Node != "" {
		t.Fatal(s)
	}
	p.run = func(ctx context.Context, c command, args []string, dir string, env []string) (string, string, bool) {
		if c.path == "codex" {
			return "", "Logged in using an API key - abc", true
		}
		return orig(ctx, c, args, dir, env)
	}
	if s := p.inspect(t.Context(), false); s.Ready || !strings.Contains(s.Reason, "API key") {
		t.Fatal(s)
	}
}

func TestLoopCommandBoundaries(t *testing.T) {
	p := pairFixture(t)
	for _, edit := range []bool{true, false} {
		for _, name := range []string{"claude", "codex"} {
			c, args, err := p.turnCommand(name, edit)
			s := strings.Join(args, " ")
			if err != nil || c.path != name || strings.Contains(s, "bypass") || strings.Contains(s, "--bare") || strings.Contains(s, "full-access") {
				t.Fatal(s)
			}
			if name == "codex" {
				if !strings.Contains(s, `forced_login_method="chatgpt"`) || !strings.Contains(s, `model_provider="openai"`) ||
					strings.Contains(s, "--sandbox workspace-write") != edit || strings.Contains(s, "--sandbox read-only") == edit || !strings.HasSuffix(s, "--json -") {
					t.Fatal(s)
				}
			} else if !strings.Contains(s, "--restricted") || strings.Contains(s, "Bash") || strings.Contains(s, "Edit,Write") != edit {
				t.Fatal(s)
			}
		}
	}
	if _, _, err := p.turnCommand("unknown", true); err == nil {
		t.Fatal("unknown program")
	}
}

func TestLoopProtocol(t *testing.T) {
	for _, msg := range []string{"unknown option", "usage limit reached", "not logged in", "sandbox failed", "unknown failure"} {
		err := turnFailure("claude", msg+" private-text")
		if err == nil || strings.Contains(err.Error(), "private-text") {
			t.Fatal("leaked tool diagnostics")
		}
	}
	wrap := func(v string) []byte {
		b, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": v})
		return b
	}
	const ok = `{"status":"approved","summary":"All clear"}`
	if got, err := parseReport("claude", "review", wrap(ok)); err != nil || got.Status != "approved" {
		t.Fatal(got, err)
	}
	for _, v := range []string{ok + " extra", `{"status":"ready","summary":"wrong role"}`, `{"status":"approved","summary":"   "}`, `{"status":"approved","summary":"one","Summary":"two"}`,
		`{"status":"approved","summary":"ok","command":"exit 0"}`, `{"status":"approved","summary":"sk-xxxxxxxxxxxxxxxxxxx"}`, `{"status":"approved","summary":"\u202elook"}`, "\x60\x60\x60json\n\x60\x60\x60"} {
		if _, err := parseReport("claude", "review", wrap(v)); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
	raw := string(wrap(ok))
	for _, v := range []string{strings.Replace(raw, "false", "true", 1), strings.Replace(raw, "success", "error", 1), `{"permission_denials":[{}],` + raw[1:]} {
		if _, err := parseReport("claude", "review", []byte(v)); err == nil {
			t.Error("failure accepted")
		}
	}
	start := `{"type":"thread.started"}
{"type":"turn.started"}
{"type":"item.completed","item":{"type":"command_execution","output":"private"}}
`
	item, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": ok}})
	reply := start + string(item) + "\n"
	const end = `{"type":"turn.completed"}`
	if got, err := parseReport("codex", "review", []byte(reply+end)); err != nil || got.Summary != "All clear" {
		t.Fatal(got, err)
	}
	for _, v := range []string{reply, start + end, reply + `{"type":"turn.failed"}`, reply + end + "\n" + end, reply + `{"type":"error"}` + "\n" + end} {
		if _, err := parseReport("codex", "review", []byte(v)); err == nil {
			t.Fatal("incomplete or invalid turn accepted")
		}
	}
}
