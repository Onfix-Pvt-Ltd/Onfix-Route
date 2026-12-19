package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/codingtools"
)

func TestAgentPlan(t *testing.T) {
	for _, bad := range []agentPreview{
		{Lead: "other", Workflow: "decide", Task: "task"},
		{Lead: "codex", Workflow: "run", Task: "task"},
		{Lead: "claude", Workflow: "build", Task: "  "},
		{Lead: "codex", Workflow: "build", Task: "secret\u202e.txt"},
		{Lead: "claude", Workflow: "decide", Task: "api_key=privatestring"},
		{Lead: "codex", Workflow: "build", Task: strings.Repeat("a", 2001)},
	} {
		if _, err := makeAgentPlan(bad); err == nil {
			t.Error("invalid request accepted")
		}
	}
	long := strings.Repeat("界", 2000)
	p, err := makeAgentPlan(agentPreview{Lead: "claude", Workflow: "build", Connected: true, Task: long})
	if err != nil || p.steps != [3]agentStep{{"claude", "plan"}, {"codex", "implement"}, {"claude", "review"}} {
		t.Fatal(p, err)
	}
	if n := len([]rune(p.brief(2, []string{long, long}))); n > 8000 {
		t.Fatal(n)
	}
}

type agentFrame struct {
	Session, Result, Message, Tool, Phase, Summary string
	Ready, Picked, Turn, Report                    int
	Waiting                                        bool
	Output                                         []byte
}

func TestAgentsRun(t *testing.T) {
	for _, mode := range []string{"auto", "pause", "stop", "policy", "disconnect", "logout", "forget", "failure", "secret", "expiry", "branch", "setup"} {
		t.Run(mode, func(t *testing.T) {
			f := openGroupFixture(t)
			proj, err := f.projects.folders.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			id := proj.ID
			post := func(op string, v object, status int) string {
				return f.send("/admin/studio/"+op, "", v, status, "Origin", f.base)
			}
			in := object{"id": id, "workflow": "decide", "lead": "codex", "task": "inspect the saved example", "pause": mode == "pause", "connected": mode == "pause"}
			post("agents-preview", in, 409)
			f.allow()
			var setupBlocked atomic.Bool
			f.projects.agentSetup = func(dir string, connected bool) error {
				if dir != proj.Path || connected != (mode == "pause") {
					t.Error("invalid setup check")
				}
				if setupBlocked.Load() {
					return errors.New("incompatible configuration")
				}
				return nil
			}
			f.send("/admin/studio/agents-preview", "", in, 403, "Origin", "https://example.invalid")
			var calls atomic.Int32
			exited := make(chan struct{})
			f.projects.agentTurn = func(ctx context.Context, dir string, step agentStep, brief string, connected bool, valid func() bool, stream codingtools.NativeIO, picked func()) (string, error) {
				n := int(calls.Add(1))
				if n == 1 {
					defer close(exited)
				}
				want := [3]agentStep{{"codex", "investigate"}, {"claude", "challenge"}, {"codex", "decide"}}
				if dir != proj.Path || n > 3 || step != want[n-1] || !valid() || !strings.Contains(brief, "inspect the saved example") || connected != (mode == "pause") {
					t.Error("review was changed")
					return "", errReview
				}
				if n > 1 && !strings.Contains(brief, "Proposal opal") || n == 3 && !strings.Contains(brief, "Critique blue") || strings.Contains(brief, "Only terminal") {
					t.Error("handoff mismatch")
				}
				stream.Ready()
				if connected {
					stream.Output([]byte("Only terminal"))
					select {
					case key := <-stream.Input:
						if key.Data != "typed" {
							t.Error("stale input")
						}
					case <-ctx.Done():
						return "", ctx.Err()
					}
				}
				picked()
				switch mode {
				case "policy", "stop", "disconnect", "logout", "forget":
					<-ctx.Done()
					return "", ctx.Err()
				case "failure":
					return "", errors.New("usage limit")
				case "secret":
					return "access_token=private-example", nil
				}
				return []string{"Proposal opal", "Critique blue", "Decision blue opal"}[n-1], nil
			}
			preview := func() object {
				var p struct {
					Token            string
					Steps            []agentStep
					Connected, Pause bool
				}
				if json.Unmarshal([]byte(post("agents-preview", in, 200)), &p) != nil || len(p.Steps) != 3 || p.Token == "" || p.Pause != (mode == "pause") || p.Connected != p.Pause {
					t.Fatal("preview")
				}
				return object{"id": id, "token": p.Token, "cols": 88, "rows": 22}
			}
			req := preview()
			if mode == "branch" || mode == "setup" {
				if mode == "branch" {
					if err := os.Mkdir(filepath.Join(proj.Path, ".git"), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(proj.Path, ".git", "HEAD"), []byte("ref: refs/heads/new\n"), 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					setupBlocked.Store(true)
					post("agents-preview", in, 409)
				}
				post("agents-start", req, 409)
				if calls.Load() != 0 {
					t.Fatal("launched after setup or branch changed")
				}
				return
			}
			post("agents-start", object{"id": id, "token": req["token"], "task": "override", "cols": 88, "rows": 22}, 400)
			original := f.c.Jar
			f.c.Jar, _ = cookiejar.New(nil)
			f.send("/admin/login", "", object{"token": f.admin}, 200)
			post("agents-start", req, 409)
			f.c.Jar = original
			if mode == "expiry" {
				f.send("/admin/policy", "", object{"local_only": true}, 200)
				f.allow()
				post("agents-start", req, 409)
				if calls.Load() != 0 {
					t.Fatal("stale approval launched tools")
				}
				return
			}
			body, _ := json.Marshal(req)
			r, _ := http.NewRequest("POST", f.base+"/admin/studio/agents-start", bytes.NewReader(body))
			r.Header.Set("Origin", f.base)
			r.Header.Set("Content-Type", "application/json")
			res, err := f.c.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			stream := json.NewDecoder(res.Body)
			var start agentFrame
			if stream.Decode(&start) != nil || start.Session == "" {
				t.Fatal("missing stream")
			}
			post("agents-start", req, 409)
			control := func(turn int, typ, data string, status int) {
				post("agents-control", object{"id": id, "session": start.Session, "turn": turn, "type": typ, "data": data}, status)
			}
			reports := 0
			for {
				var event agentFrame
				if err := stream.Decode(&event); err != nil {
					if mode == "logout" && errors.Is(err, io.EOF) {
						break
					}
					t.Fatal(err)
				}
				if event.Ready != 0 {
					control(event.Ready-1, "input", "stale", 409)
					control(event.Ready, "continue", "", 409)
					if mode == "pause" {
						control(event.Ready, "input", "typed", 200)
					}
				}
				if event.Picked == 1 {
					switch mode {
					case "disconnect":
						res.Body.Close()
					case "logout":
						f.send("/admin/logout", "", object{}, 200)
					case "forget":
						f.send("/admin/projects/forget", "", object{"id": id}, 200, "Origin", f.base)
					case "stop", "policy":
						post("agents-start", preview(), 409)
						control(1, "input", "bad", 409)
						if mode == "stop" {
							control(0, "stop", "", 200)
						} else {
							f.send("/admin/policy", "", object{"local_only": true}, 200)
						}
					}
					if mode == "disconnect" || mode == "logout" {
						break
					}
				}
				if event.Report != 0 {
					reports++
					if event.Report != reports || strings.Contains(event.Summary, "private-example") || event.Waiting != (mode == "pause" && reports < 3) {
						t.Fatal(event)
					}
					if event.Waiting {
						if int(calls.Load()) != reports {
							t.Fatal("automatic bypass")
						}
						control(reports, "input", "bad", 409)
						control(reports, "continue", "", 200)
						control(reports, "continue", "", 409)
					}
				}
				if event.Result != "" {
					if mode == "pause" || mode == "auto" {
						if reports != 3 || event.Result != "complete" {
							t.Fatal(event)
						}
					} else if reports > 0 || event.Result == "complete" || calls.Load() > 1 || strings.Contains(event.Message, "private-example") {
						t.Fatal(event)
					}
					break
				}
			}
			select {
			case <-exited:
			case <-time.After(time.Second * 3):
				t.Fatal("turn still running")
			}
			if mode != "logout" && len(f.state().Receipts) != 0 {
				t.Fatal("unexpected API activity")
			}
		})
	}
}
