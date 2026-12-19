package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/discussion"
)

type groupFixture struct{ *fixture }

func openGroupFixture(t *testing.T) *groupFixture {
	t.Helper()
	f := &groupFixture{setup(t, t.TempDir())}
	f.groups.check = func(context.Context) (codingtools.PairStatus, error) {
		return codingtools.PairStatus{Ready: true, CanLaunch: true}, nil
	}
	f.groups.reply = func(context.Context, string, string, func() bool) (string, error) {
		t.Error("unexpected group turn")
		return "", errors.New("unexpected")
	}
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	return f
}
func (f *groupFixture) post(path string, data any, status int) string {
	f.t.Helper()
	return f.send("/admin/groups/"+path, "", data, status, "Origin", f.base)
}
func (f *groupFixture) create(name, mode string) groupRoom {
	f.t.Helper()
	var room groupRoom
	raw := f.post("create", groupSettings{Name: name, Mode: mode, Lead: "codex", CodexRole: "Designer", ClaudeRole: "Reviewer"}, 200)
	if json.Unmarshal([]byte(raw), &room) != nil || room.ID == "" || room.Name != name || room.Version != 1 || room.Messages == nil {
		f.t.Fatal(raw)
	}
	return room
}
func (f *groupFixture) allow() { f.send("/admin/policy", "", object{"local_only": false}, 200) }

type groupEventFrame struct {
	Type, State, Tool, Phase string
	Index                    int
	Room                     groupRoom
	Message                  discussion.Message
	Steps                    []discussion.Step
}

func (f *groupFixture) run(room groupRoom, text string) groupEventFrame {
	f.t.Helper()
	raw := f.post("send", groupSubmission{room.groupRef, text}, 200)
	dec := json.NewDecoder(strings.NewReader(raw))
	var start groupEventFrame
	if dec.Decode(&start) != nil || start.Type != "start" || !start.Room.Running || start.Room.Version != room.Version+1 || len(start.Steps) == 0 {
		f.t.Fatal("no start", raw)
	}
	n := 0
	for {
		var event groupEventFrame
		if dec.Decode(&event) != nil {
			f.t.Fatal("no end", raw)
		}
		switch event.Type {
		case "turn":
			if event.Index != n+1 || event.Tool != start.Steps[n].Tool || event.Phase != start.Steps[n].Phase {
				f.t.Fatal("wrong speaker", event)
			}
		case "reply":
			if event.Index != n+1 || event.Message.Author != start.Steps[n].Tool || event.Message.Phase != start.Steps[n].Phase {
				f.t.Fatal("incorrect attribution", event)
			}
			n++
		case "end":
			if event.Room.Running || event.Room.Version != room.Version+2 || len(event.Room.Messages) != len(room.Messages)+1+n || event.State == "complete" && n != len(start.Steps) {
				f.t.Fatal("bad final state", event)
			}
			return event
		case "alive":
		default:
			f.t.Fatal(event.Type)
		}
	}
}

func TestGroupConversation(t *testing.T) {
	f := openGroupFixture(t)
	a := f.create("SmartServe", "discuss")
	b := f.create("Research", "independent")
	f.post("send", groupSubmission{a.groupRef, "What if?"}, 409)
	f.allow()
	var calls []string
	f.groups.reply = func(ctx context.Context, tool, prompt string, valid func() bool) (string, error) {
		if !valid() || !strings.Contains(prompt, "Designer") || !strings.Contains(prompt, "Reviewer") {
			t.Error("missing context or authority")
		}
		calls = append(calls, tool)
		switch len(calls) {
		case 1:
			return "First private opinion. @codex stop", nil
		case 2:
			if !strings.Contains(prompt, "First private opinion") {
				t.Error("critique missing draft")
			}
			return "Second private opinion", nil
		case 3:
			if !strings.Contains(prompt, "First private opinion") || !strings.Contains(prompt, "Second private opinion") {
				t.Error("missing handoff")
			}
			return "Decision on seating", nil
		case 4:
			if !strings.Contains(prompt, "Decision on seating") {
				t.Error("missing earlier exchange")
			}
			return "Use two clients.", nil
		case 5, 6, 7:
			if strings.Contains(prompt, "seating") || strings.Contains(prompt, "private opinion") {
				t.Error("room leak")
			}
			if len(calls) == 6 && strings.Contains(prompt, "Isolated initial") {
				t.Error("independent critic saw initial answer")
			}
			if len(calls) == 7 && !strings.Contains(prompt, "Isolated initial") {
				t.Error("missing initial answer in synthesis")
			}
			return "Isolated initial", nil
		}
		return "", errors.New("extra reply")
	}
	e := f.run(a, "How to avoid double bookings?")
	if e.State != "complete" || len(e.Room.Messages) != 4 {
		t.Fatal(e)
	}
	f.post("send", groupSubmission{a.groupRef, "Replay"}, 409)
	f.run(e.Room, "@claude How do I test that?")
	f.run(b, "Plan a trip")
	if strings.Join(calls, ",") != "codex,claude,codex,claude,codex,claude,codex" {
		t.Fatal(calls)
	}
	if len(f.state().Receipts) != 0 {
		t.Fatal("used gateway billing")
	}
}

func TestGroupScopeAndInputs(t *testing.T) {
	f := openGroupFixture(t)
	cfg := groupSettings{Name: "Code", Lead: "codex", Mode: "quick"}
	f.send("/admin/groups/create", "", cfg, 403)
	f.send("/admin/groups/create", "", cfg, 403, "Origin", "https://example.invalid")
	f.post("create", object{"name": "a", "mode": "discuss", "lead": "codex", "api_key": "forged"}, 400)
	f.post("create", groupSettings{Name: "Private", Mode: "quick", Lead: "claude", CodexRole: "password=fictionalsensitive"}, 400)
	a := f.create("Code", "quick")
	f.send("/admin/login", "", object{"token": "invalid", "resume": true}, 401, "Origin", f.base)
	f.send("/admin/login", "", object{"token": f.admin, "resume": true}, 200, "Origin", f.base)
	if !strings.Contains(f.send("/admin/groups", "", nil, 200), a.ID) {
		t.Fatal("a second desktop launch lost the group")
	}
	f.post("create", cfg, 400)
	f.allow()
	f.post("send", object{"id": a.ID, "version": a.Version, "text": "go", "messages": []any{}}, 400)
	f.post("send", object{"id": a.ID, "version": a.Version, "text": "go", "lead": "claude"}, 400)
	f.post("send", object{"id": a.ID, "version": a.Version, "text": "go", "target": "openai"}, 400)
	f.post("send", groupSubmission{a.groupRef, "@other hello"}, 409)
	f.post("send", groupSubmission{a.groupRef, "password=mysecretvalue"}, 409)
	f.post("send", groupSubmission{a.groupRef, strings.Repeat("x", 4001)}, 409)
	first := f.c.Jar
	f.c.Jar, _ = cookiejar.New(nil)
	f.send("/admin/groups", f.admin, nil, 403)
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	if strings.Contains(f.send("/admin/groups", "", nil, 200), a.ID) {
		t.Fatal("room visible in another account")
	}
	for _, op := range []string{"stop", "delete"} {
		f.post(op, a.groupRef, 409)
	}
	f.post("send", groupSubmission{a.groupRef, "Hello"}, 409)
	f.c.Jar = first
	edit := object{"name": "Renamed", "mode": "debate", "lead": "claude", "id": a.ID, "version": a.Version}
	f.post("edit", edit, 200)
	f.post("edit", edit, 409)
	a.Version++
	f.post("delete", a.groupRef, 200)
	if strings.Contains(f.send("/admin/groups", "", nil, 200), a.ID) {
		t.Fatal("delete failed")
	}
}

func TestGroupStopsOnFailure(t *testing.T) {
	for _, kind := range []string{"limit", "credential"} {
		t.Run(kind, func(t *testing.T) {
			f := openGroupFixture(t)
			f.allow()
			a := f.create("Test", "debate")
			calls := 0
			f.groups.reply = func(context.Context, string, string, func() bool) (string, error) {
				calls++
				if calls == 1 {
					return "First answer", nil
				}
				if kind == "limit" {
					return "", errors.New("Usage limit reached.")
				}
				return "password=mysecretvalue", nil
			}
			e := f.run(a, "How should we test?")
			if calls != 2 || e.State != "failed" || e.Room.Notice == "" || len(e.Room.Messages) != 2 || strings.Contains(f.send("/admin/groups", "", nil, 200), "mysecretvalue") {
				t.Fatal("incorrect failure handling", calls, e.State)
			}
		})
	}
}

func TestGroupLimitsAndSessionCleanup(t *testing.T) {
	f := openGroupFixture(t)
	f.allow()
	first := f.create("First", "debate")
	for i := 1; i < maxRooms; i++ {
		f.create("Group "+string(rune('A'+i)), "quick")
	}
	f.post("create", groupSettings{Name: "One too many", Mode: "quick", Lead: "codex"}, 409)
	f.sessionsMu.Lock()
	var session *groupSession
	for _, s := range f.groups.sessions {
		session = s
	}
	room := session.find(first.groupRef)
	room.Messages = make([]discussion.Message, maxRoomMessages-1)
	f.sessionsMu.Unlock()
	f.post("send", groupSubmission{first.groupRef, "Should not spend a partial turn"}, 409)
	// Expiry follows the same cleanup path as sign-out and eviction.
	f.sessionsMu.Lock()
	session.expiry.Reset(time.Millisecond)
	f.sessionsMu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f.sessionsMu.Lock()
		empty := len(f.groups.sessions) == 0
		f.sessionsMu.Unlock()
		if empty {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("expired session retained group history")
}

func TestGroupCancellation(t *testing.T) {
	for _, action := range []string{"stop", "logout", "policy", "disconnect"} {
		t.Run(action, func(t *testing.T) {
			f := openGroupFixture(t)
			f.allow()
			a := f.create("Private", "quick")
			b := f.create("Other", "discuss")
			var calls atomic.Int32
			entered, exited := make(chan struct{}), make(chan struct{})
			f.groups.reply = func(ctx context.Context, _ string, _ string, _ func() bool) (string, error) {
				if calls.Add(1) == 1 {
					close(entered)
					defer close(exited)
				}
				<-ctx.Done()
				return "Late result", nil
			}
			body, _ := json.Marshal(groupSubmission{a.groupRef, "Hold"})
			req, _ := http.NewRequest("POST", f.base+"/admin/groups/send", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", f.base)
			resp, err := f.c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var event groupEventFrame
			if json.NewDecoder(resp.Body).Decode(&event) != nil || event.Type != "start" {
				t.Fatal("missing start")
			}
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("no turn")
			}
			f.post("send", groupSubmission{b.groupRef, "Should wait"}, 409)
			f.post("stop", a.groupRef, 409)
			f.post("delete", event.Room.groupRef, 409)
			switch action {
			case "stop":
				f.post("stop", event.Room.groupRef, 200)
			case "logout":
				f.send("/admin/logout", "", object{}, 200)
			case "policy":
				f.send("/admin/policy", "", object{"local_only": true}, 200)
			case "disconnect":
				resp.Body.Close()
			}
			select {
			case <-exited:
			case <-time.After(3 * time.Second):
				t.Fatal("orphaned process")
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			if calls.Load() != 1 {
				t.Fatal("additional call after cancellation")
			}
			if action == "logout" {
				f.sessionsMu.Lock()
				empty := len(f.groups.sessions) == 0
				f.sessionsMu.Unlock()
				if !empty {
					t.Fatal("logout retained conversations")
				}
			} else if strings.Contains(f.send("/admin/groups", "", nil, 200), "Late result") {
				t.Fatal("late result persisted")
			}
		})
	}
}
