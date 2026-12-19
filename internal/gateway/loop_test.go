package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"llmr.local/internal/codingtools"
)

func TestLoopReview(t *testing.T) {
	for _, in := range []loopPreview{
		{Mode: "team", Task: "x", Lead: "codex", Rounds: 0},
		{Mode: "team", Task: "x", Lead: "claude", Rounds: 5},
		{Mode: "team", Task: "x", Lead: "openai", Rounds: 2},
		{Mode: "team", Task: "x", Lead: "claude", Rounds: 2, ClaudeRole: "tests"},
		{Mode: "auto", Task: "x", Lead: "claude", Rounds: 2, ClaudeRole: "tests", CodexRole: "ui"},
		{Mode: "auto", Task: "x", Rounds: 2, ClaudeRole: "other", CodexRole: "ui"},
		{Mode: "team", Task: "x", Lead: "claude", Rounds: 1, Check: "exit 0\nexit 1"},
		{Mode: "team", Task: "x", Lead: "claude", Rounds: 1, Check: "\u202eexit 0"},
		{Mode: "team", Task: "x", Lead: "claude", Rounds: 1, Check: strings.Repeat("x", 501)},
		{Mode: "team", Task: "x\x00", Lead: "claude", Rounds: 1},
		{Mode: "team", Task: strings.Repeat("x", 2001), Lead: "claude", Rounds: 1},
	} {
		if _, _, err := planLoop(in); err == nil {
			t.Errorf("accepted invalid plan %+v", in)
		}
	}
	p, _, err := planLoop(loopPreview{Mode: "auto", Task: "Fix mobile layout", ClaudeRole: "performance", CodexRole: "ui", Rounds: 3})
	if err != nil || p.Lead != "codex" || p.Reviewer() != "claude" {
		t.Fatal(p, err)
	}
}

func TestLoopStream(t *testing.T) {
	for _, stop := range []string{"normal", "disconnect", "logout", "forget", "stop"} {
		t.Run(stop, func(t *testing.T) {
			f := setup(t, t.TempDir())
			project, err := f.projects.folders.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			id := project.ID
			post := func(op string, b object, status int) string {
				return f.send("/admin/studio/"+op, "", b, status, "Origin", f.base)
			}
			input := object{"id": id, "mode": "team", "task": "private task", "lead": "codex", "rounds": 2, "check": "node --test"}
			exited := make(chan struct{})
			f.projects.loop = func(ctx context.Context, dir string, p codingtools.LoopPlan, valid func() bool, emit func(codingtools.LoopEvent)) codingtools.LoopResult {
				defer close(exited)
				if dir != project.Path || p.Task != "private task" || p.Lead != "codex" || p.Rounds != 2 || p.Check != "node --test" || !valid() {
					t.Error("unreviewed launch")
				}
				emit(codingtools.LoopEvent{Round: 1, Phase: "implement", State: "running", Tool: "codex", Message: "running"})
				if stop != "normal" {
					<-ctx.Done()
				}
				return codingtools.LoopResult{Round: 1, State: "complete", Message: "finished"}
			}
			post("loop-preview", input, 401)
			f.send("/admin/studio/loop-preview", f.admin, input, 403, "Origin", f.base)
			f.send("/admin/login", "", object{"token": f.admin}, 200)
			f.send("/admin/studio/loop-preview", "", input, 403, "Origin", "https://other.invalid")
			preview := func() object {
				raw := post("loop-preview", input, 200)
				var res struct{ Target, Reviewer, Token, Check string }
				if strings.Contains(raw, "private task") || json.Unmarshal([]byte(raw), &res) != nil || res.Target != "codex" || res.Reviewer != "claude" || res.Check != "node --test" || res.Token == "" {
					t.Fatal("preview")
				}
				return object{"id": id, "token": res.Token}
			}
			rejected := preview()
			post("reject", rejected, 200)
			post("loop-start", rejected, 409)
			reqBody := preview()
			post("loop-start", object{"id": id, "token": reqBody["token"], "check": "new command"}, 400)
			post("native-start", object{"id": id, "token": reqBody["token"], "cols": 80, "rows": 24}, 409)
			orig := f.c.Jar
			f.c.Jar, _ = cookiejar.New(nil)
			f.send("/admin/login", "", object{"token": f.admin}, 200)
			post("loop-start", reqBody, 409)
			f.c.Jar = orig
			body, _ := json.Marshal(reqBody)
			req, _ := http.NewRequest("POST", f.base+"/admin/studio/loop-start", bytes.NewReader(body))
			req.Header.Set("Origin", f.base)
			req.Header.Set("Content-Type", "application/json")
			response, err := f.c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			dec := json.NewDecoder(response.Body)
			var row struct {
				Session  string
				Progress codingtools.LoopEvent
				Result   codingtools.LoopResult
			}
			if dec.Decode(&row) != nil || row.Session == "" || dec.Decode(&row) != nil || row.Progress.Tool != "codex" {
				t.Fatal("no progress")
			}
			post("loop-start", reqBody, 409)
			if stop == "normal" {
				if dec.Decode(&row) != nil || row.Result.State != "complete" {
					t.Fatal("missing completion")
				}
			} else {
				post("loop-start", preview(), 409)
				post("native-control", object{"id": id, "session": row.Session, "type": "input", "data": "yes"}, 400)
				ctl := object{"id": id, "session": row.Session, "type": "stop"}
				f.c.Jar, _ = cookiejar.New(nil)
				f.send("/admin/login", "", object{"token": f.admin}, 200)
				post("native-control", ctl, 409)
				f.c.Jar = orig
				switch stop {
				case "stop":
					post("native-control", ctl, 200)
				case "forget":
					f.send("/admin/projects/forget", "", object{"id": id}, 200, "Origin", f.base)
				case "logout":
					f.send("/admin/logout", "", object{}, 200)
				case "disconnect":
					response.Body.Close()
				}
			}
			select {
			case <-exited:
			case <-time.After(3 * time.Second):
				t.Fatal("orphaned loop")
			}
			if s := f.state(); len(s.Receipts) != 0 || !s.LocalOnly || s.Pinned != "demo" {
				t.Fatal("used gateway inference")
			}
		})
	}
}
