package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/codingtools"
)

func TestNativeRouting(t *testing.T) {
	for _, tc := range []struct{ task, a, b, want string }{
		{"Update the dashboard layout", "performance", "ui", "codex"},
		{"Optimize booking queries", "performance", "ui", "claude"},
		{"Optimize booking queries", "ui", "performance", "codex"},
		{"Add tests for the UI", "tests", "ui", "claude"},
		{"Review a performance change", "performance", "review", "codex"},
		{"Summarize", "performance", "general", "codex"},
		{"Ambiguous", "performance", "ui", "claude"},
	} {
		c, why, err := selectNative(nativePreview{Task: tc.task, Mode: "auto", ClaudeRole: tc.a, CodexRole: tc.b})
		if err != nil || c.target != tc.want || c.workflow != "" || why == "" {
			t.Fatalf("wrong routing for %s", tc.task)
		}
	}
	for _, workflow := range []string{"review", "challenge", "delegate"} {
		c, _, err := selectNative(nativePreview{Mode: "team", Workflow: workflow, Task: "Design a form"})
		if err != nil || c.target != "claude" || c.workflow != workflow {
			t.Fatal(workflow)
		}
	}
}

func TestNativeBoundary(t *testing.T) {
	f := setup(t, t.TempDir())
	p, err := f.projects.folders.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var launched atomic.Int32
	f.projects.native = func(context.Context, string, string, string, func() bool, codingtools.NativeIO) error {
		launched.Add(1)
		return nil
	}
	preview := object{"id": p.ID, "mode": "team", "workflow": "challenge", "task": "sensitive draft"}
	const path = "/admin/studio/native-preview"
	f.send(path, f.admin, preview, 403, "Origin", f.base)
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	f.send(path, "", preview, 403, "Origin", "https://example.org")
	post := func(op string, data object, status int) string {
		return f.send("/admin/studio/native-"+op, "", data, status, "Origin", f.base)
	}
	for _, body := range []object{
		{"id": p.ID, "mode": "team", "workflow": "install", "task": "ok"},
		{"id": p.ID, "mode": "team", "workflow": "review", "claude_role": "ui", "task": "ok"},
		{"id": p.ID, "mode": "team", "workflow": "review", "task": "ok", "args": []string{"--print"}},
		{"id": p.ID, "mode": "auto", "claude_role": "performance", "codex_role": "bad", "task": "ok"},
		{"id": p.ID, "mode": "auto", "claude_role": "tests", "codex_role": "ui", "workflow": "challenge", "task": "ok"},
		{"id": p.ID, "mode": "team", "workflow": "review", "task": strings.Repeat("a", 2001)},
		{"id": p.ID, "mode": "team", "workflow": "review", "task": " "},
	} {
		post("preview", body, 400)
	}
	var approval struct{ Token string }
	raw := post("preview", preview, 200)
	if json.Unmarshal([]byte(raw), &approval) != nil || approval.Token == "" || strings.Contains(raw, "sensitive draft") {
		t.Fatal("invalid preview")
	}
	post("start", object{"id": p.ID, "token": approval.Token, "cols": 0, "rows": 34}, 400)
	post("start", object{"id": p.ID, "token": approval.Token, "cols": 80, "rows": 24, "target": "codex"}, 400)
	post("start", object{"id": p.ID, "token": approval.Token, "cols": 80, "rows": 24, "command": "cmd.exe"}, 400)
	f.send("/admin/studio/run", "", object{"id": p.ID, "token": approval.Token}, 409, "Origin", f.base)
	f.send("/admin/studio/reject", "", object{"id": p.ID, "token": approval.Token}, 200, "Origin", f.base)
	post("start", object{"id": p.ID, "token": approval.Token, "cols": 80, "rows": 24}, 409)
	post("control", object{"id": p.ID, "session": "guess", "type": "stop"}, 409)
	if launched.Load() != 0 {
		t.Fatal("invalid request spawned a process")
	}
}

func TestNativeLifetime(t *testing.T) {
	for _, end := range []string{"stop", "logout", "forget", "disconnect", "closed"} {
		t.Run(end, func(t *testing.T) {
			f := setup(t, t.TempDir())
			p, err := f.projects.folders.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			other, err := f.projects.folders.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			called := make(chan struct{})
			f.projects.native = func(ctx context.Context, path, target, workflow string, valid func() bool, s codingtools.NativeIO) error {
				defer close(called)
				if path != p.Path || target != "claude" || workflow != "delegate" || !valid() {
					t.Error("launch changed")
				}
				s.Output([]byte("initial"))
				s.Ready()
				for {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case event := <-s.Input:
						if event.Data == "quit" {
							return nil
						}
						s.Output([]byte(event.Data))
					}
				}
			}
			f.send("/admin/login", "", object{"token": f.admin}, 200)
			post := func(op string, data object, code int) string {
				return f.send("/admin/studio/native-"+op, "", data, code, "Origin", f.base)
			}
			var preview struct{ Token string }
			if json.Unmarshal([]byte(post("preview", object{"id": p.ID, "mode": "team", "workflow": "delegate", "task": "fixture"}, 200)), &preview) != nil {
				t.Fatal("preview")
			}
			start := object{"id": p.ID, "token": preview.Token, "cols": 80, "rows": 24}
			b, _ := json.Marshal(start)
			req, _ := http.NewRequest("POST", f.base+"/admin/studio/native-start", bytes.NewReader(b))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", f.base)
			r, err := f.c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Body.Close()
			dec := json.NewDecoder(r.Body)
			var row struct {
				Session string
				Output  []byte
				Ended   bool
			}
			if dec.Decode(&row) != nil || row.Session == "" || dec.Decode(&row) != nil || string(row.Output) != "initial" {
				t.Fatal("bad terminal stream")
			}
			post("start", start, 409)
			input := object{"id": p.ID, "session": row.Session, "type": "input", "data": "hello"}
			original := f.c.Jar
			f.c.Jar, _ = cookiejar.New(nil)
			f.send("/admin/login", "", object{"token": f.admin}, 200)
			post("control", input, 409)
			f.c.Jar = original
			post("control", object{"id": other.ID, "session": row.Session, "type": "stop"}, 409)
			post("control", object{"id": p.ID, "session": row.Session, "type": "resize", "cols": 9999, "rows": 24}, 400)
			post("control", input, 200)
			if dec.Decode(&row) != nil || string(row.Output) != "hello" {
				t.Fatal("ordered input")
			}
			switch end {
			case "stop":
				post("control", object{"id": p.ID, "session": row.Session, "type": "stop"}, 200)
			case "logout":
				f.send("/admin/logout", "", object{}, 200)
			case "forget":
				f.send("/admin/projects/forget", "", object{"id": p.ID}, 200, "Origin", f.base)
			case "disconnect":
				r.Body.Close()
			case "closed":
				input["data"] = "quit"
				post("control", input, 200)
				if dec.Decode(&row) != nil || !row.Ended {
					t.Fatal("missing exit")
				}
			}
			select {
			case <-called:
			case <-time.After(2 * time.Second):
				t.Fatal("session leaked")
			}
			if s := f.state(); len(s.Receipts) != 0 || !s.LocalOnly || s.Pinned != "demo" {
				t.Fatal("native session used gateway routing")
			}
		})
	}
}
