package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/collab"
)

func TestMixedTeams(t *testing.T) {
	for _, scenario := range []string{"discussion", "build", "auto", "expired", "secret", "logout", "stale", "branch", "limit", "invalidReview", "localRead", "unsafeRead", "wrongKind", "localBlocked", "busy", "changePlan", "earlyApproval", "noReason", "blocked", "rejected", "tooManyReads"} {
		t.Run(scenario, func(t *testing.T) {
			s := setupStudio(t)
			var local, native, checks atomic.Int32
			var invalid atomic.Bool
			s.groups.check = func(ctx context.Context) (codingtools.PairStatus, error) {
				checks.Add(1)
				tools := []codingtools.Tool{{Name: "claude", Installed: true, State: "signed_in", Billing: "Claude Pro"}, {Name: "codex", Installed: true, State: "signed_in", Billing: "ChatGPT"}}
				if invalid.Load() {
					tools[0].Billing = "API key"
					if scenario == "changePlan" {
						tools[0].Billing = "Claude Max"
					}
				}
				return codingtools.PairStatus{Ready: true, CanLaunch: true, Tools: tools}, nil
			}
			s.projects.agentSetup = func(dir string, c bool) error { return nil }
			model := s.add(ModelInput{Kind: "custom", Protocol: "chat", BaseURL: "http://127.0.0.1:18887/v1", Model: "willow"})
			markResponseReady(t, s.fixture, model)
			item := catalogFor(t, s.fixture, "saved")[0]
			member := codingMember{item.ID, item.Revision, "tests"}
			project := s.project.ID
			in := object{"id": project, "lead": "codex", "workflow": "decide", "strategy": "team", "codexrole": "ui", "clauderole": "architecture", "members": []codingMember{member}, "rounds": 1, "context": collab.Context{Mode: "discuss", Prompt: "Write tests for reservations"}}
			if scenario == "discussion" {
				in["workflow"] = "discuss"
				project = ""
				in["id"] = ""
			}
			if scenario == "build" || scenario == "invalidReview" || scenario == "earlyApproval" || scenario == "noReason" || scenario == "rejected" {
				in["workflow"] = "build"
				in["rounds"] = 2
			}
			if scenario == "auto" {
				in["strategy"] = "auto"
			}
			if scenario == "localRead" || scenario == "unsafeRead" || scenario == "tooManyReads" {
				in["localtools"] = true
				if err := os.WriteFile(filepath.Join(s.project.Path, "sample.txt"), []byte("rose sample"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			s.hosted.Transport = workspaceTransport(func(r *http.Request) (int, string) { t.Error("reached hosted API"); return 500, "" })
			s.local.Transport = workspaceTransport(func(r *http.Request) (int, string) {
				if r.URL.Host != "127.0.0.1:18887" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected local target")
				}
				n := local.Add(1)
				var msg struct{ Messages []chatTurn }
				if json.NewDecoder(r.Body).Decode(&msg) != nil || len(msg.Messages) != 1 {
					t.Error("unexpected local input")
					return 400, ""
				}
				prompt := msg.Messages[0].Content
				if scenario != "auto" && !strings.Contains(prompt, "Saffron") {
					t.Error("missing lead")
				}
				reply := "Orchid"
				if scenario == "localRead" && n == 1 || scenario == "tooManyReads" {
					reply = "{\"operation\":\"read\",\"path\":\"sample.txt\"}"
				}
				if scenario == "unsafeRead" {
					reply = "{\"operation\":\"read\",\"path\":\"../private\"}"
				}
				if n == 2 && !strings.Contains(prompt, "rose sample") {
					t.Error("missing evidence")
				}
				if scenario == "secret" {
					reply = "password: shouldnotpass"
				}
				body, _ := json.Marshal(object{"choices": []any{object{"index": 0, "message": object{"role": "assistant", "content": reply}, "finish_reason": "stop"}}})
				return 200, string(body)
			})
			respond := func(tool, brief string) (string, error) {
				n := native.Add(1)
				if !strings.Contains(brief, "Write tests for reservations") {
					t.Error("task lost")
				}
				if n == 1 {
					if scenario == "blocked" {
						return "BLOCKED: Please clarify the task.", nil
					}
					if tool != "codex" {
						t.Error("wrong lead")
					}
					if scenario == "logout" {
						invalid.Store(true)
					}
					if scenario == "limit" {
						return "", errors.New("usage limit")
					}
					return "Saffron", nil
				}
				if !strings.Contains(brief, "Orchid") || strings.Contains(brief, "rose sample") {
					t.Error("local summary or isolation failure")
				}
				if n == 2 || n == 4 {
					if tool != "claude" || n == 4 && !strings.Contains(brief, "REVISE") {
						t.Error("handoff")
					}
					return "Aster", nil
				}
				if !strings.Contains(brief, "Aster") {
					t.Error("partner response missing")
				}
				if scenario == "build" && n == 3 || scenario == "rejected" {
					return "REVISE please add coverage", nil
				}
				if scenario == "invalidReview" {
					return "Probably okay", nil
				}
				if scenario == "noReason" {
					return "APPROVE", nil
				}
				return "APPROVE complete", nil
			}
			s.groups.reply = func(ctx context.Context, name, brief string, valid func() bool) (string, error) {
				return respond(name, brief)
			}
			s.projects.agentTurn = func(ctx context.Context, dir string, step agentStep, brief string, connected bool, valid func() bool, stream codingtools.NativeIO, picked func()) (string, error) {
				if !valid() || dir != s.project.Path || connected {
					t.Error("wrong scope")
				}
				stream.Ready()
				picked()
				return respond(step.Tool, brief)
			}
			s.post("mixed-plan", in, 409)
			if checks.Load() != 0 {
				t.Fatal("local-only probe")
			}
			s.send("/admin/policy", s.admin, object{"local_only": false}, 200)
			if scenario == "wrongKind" {
				in["members"] = codingCatalog(s, "gemini", entry{Model: "gemini", Protocol: "chat"})
				s.post("mixed-plan", in, 409)
				in["members"] = []codingMember{member, member}
				s.post("mixed-plan", in, 409)
				in["members"] = []codingMember{member}
				invalid.Store(true)
				s.post("mixed-plan", in, 409)
				return
			}
			k := s.review("mixed-plan", in)
			if local.Load()+native.Load() != 0 {
				t.Error("preflight executed a task")
			}
			run := object{"id": project, "token": k, "cols": 88, "rows": 24}
			s.post("agents-start", run, 409)
			switch scenario {
			case "busy":
				s.studio.mu.Lock()
				err := s.studio.reserveLocked("other", project, func() {})
				s.studio.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				defer s.studio.release(project)
				s.post("mixed-start", run, 409)
				if native.Load()+local.Load() != 0 {
					t.Error("second writer launched")
				}
				return
			case "changePlan":
				invalid.Store(true)
			case "expired":
				s.post("reject", object{"id": project, "token": k}, 200)
			case "stale":
				s.send("/admin/pin", s.admin, object{"id": "demo"}, 200)
				s.send("/admin/delete", s.admin, object{"id": model}, 200)
			case "branch":
				if err := os.Mkdir(filepath.Join(s.project.Path, ".git"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(s.project.Path, ".git", "HEAD"), []byte("ref: refs/heads/changed\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "localBlocked":
				s.send("/admin/policy", s.admin, object{"local_only": true}, 200)
			}
			if scenario == "branch" || scenario == "stale" || scenario == "expired" || scenario == "localBlocked" {
				s.post("mixed-start", run, 409)
				if native.Load()+local.Load() != 0 {
					t.Error("launched after revocation")
				}
				return
			}
			raw := s.post("mixed-start", run, 200)
			s.post("mixed-start", run, 409)
			expect := func(want string, n, l int32) {
				if !strings.Contains(raw, "\"result\":\""+want+"\"") || n != native.Load() || l != local.Load() || strings.Contains(raw, "shouldnotpass") {
					t.Fatalf("got native=%d local=%d: %s", native.Load(), local.Load(), raw)
				}
			}
			switch scenario {
			case "changePlan":
				expect("failed", 0, 0)
			case "blocked":
				expect("blocked", 1, 0)
			case "rejected":
				expect("blocked", 5, 1)
			case "tooManyReads":
				expect("failed", 1, 3)
			case "logout", "limit":
				expect("failed", 1, 0)
			case "unsafeRead", "secret":
				expect("failed", 1, 1)
			case "auto":
				expect("complete", 0, 1)
			case "localRead":
				expect("complete", 3, 2)
			case "build":
				expect("complete", 5, 1)
			case "invalidReview", "noReason":
				expect("blocked", 3, 1)
			default:
				expect("complete", 3, 1)
			}
		})
	}
}
