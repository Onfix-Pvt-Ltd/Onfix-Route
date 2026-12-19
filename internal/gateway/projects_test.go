package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/projects"
)

func TestProjectDashboardBoundary(t *testing.T) {
	f := setup(t, t.TempDir())
	var calls atomic.Int32
	f.projects.login = func(string) error { calls.Add(1); return nil }
	f.projects.launch = func(string, string) error { calls.Add(1); return nil }
	f.projects.status = func(context.Context) []codingtools.Tool { calls.Add(1); return nil }
	f.projects.browse = func(context.Context) (string, error) { calls.Add(1); return "", nil }

	f.send("/admin/projects", "", nil, 401)
	f.send("/admin/projects", f.store.key, nil, 401)
	f.send("/admin/projects", f.admin, nil, 403)
	if !strings.Contains(f.send("/admin/projects/support", f.admin, nil, 200), `"editor":true`) {
		t.Fatal("desktop launcher needs to know that this version includes the editor")
	}
	action := "/admin/projects/login"
	login := object{"tool": "claude"}
	f.send(action, f.admin, login, 403, "Origin", f.base)
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	f.send(action, "", login, 403)
	f.send(action, "", login, 403, "Origin", "https://other.invalid")
	f.send(action, "", login, 403, "Origin", f.base, "Sec-Fetch-Site", "cross-site")
	post := func(op string, in any, code int) string {
		return f.send("/admin/projects/"+op, "", in, code, "Origin", f.base)
	}
	post("login", object{"tool": "powershell"}, 400)
	post("login", object{"tool": "claude", "args": "--dangerously-skip-permissions"}, 400)
	post("login", json.RawMessage(`{"tool":"claude","Tool":"codex"}`), 400)
	post("login", json.RawMessage(`null`), 400)
	post("launch", login, 400)
	post("launch", object{"tool": "codex", "id": "unknown"}, 409)
	post("launch", object{"tool": "codex", "id": "id", "path": t.TempDir()}, 400)
	post("browse", object{"command": "start"}, 400)
	post("tools", object{"env": "new"}, 400)
	post("open", object{"path": "relative"}, 409)
	root := t.TempDir()
	post("create", object{"parent": root, "name": "../bad"}, 409)
	err := post("clone", object{"parent": root, "repo": "https://private-credential@github.com/example/repo"}, 409)
	if strings.Contains(err, "private-credential") {
		t.Fatal("leaked invalid credential")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid request invoked a desktop operation")
	}
	post("login", login, 200)
	post("login", login, 409)
	f.send("/admin/logout", "", object{}, 200)
	f.send(action, "", login, 401, "Origin", f.base)
	if calls.Load() != 1 {
		t.Fatal("replayed launch action")
	}
}

func TestProjectOpenLaunchAndForget(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, t.TempDir())
	var calls atomic.Int32
	f.projects.login = func(string) error { t.Error("unexpected login"); return nil }
	f.projects.launch = func(tool, path string) error {
		calls.Add(1)
		if tool != "claude" || path != dir {
			t.Error("launch did not resolve the selected project")
		}
		return nil
	}
	f.projects.browse = func(context.Context) (string, error) { return dir, nil }
	f.projects.status = func(context.Context) []codingtools.Tool {
		return []codingtools.Tool{{Name: "claude", State: "signed_in", Billing: "Claude Pro", Installed: true, CanLaunch: true}}
	}
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	post := func(op string, in any, code int) string {
		return f.send("/admin/projects/"+op, "", in, code, "Origin", f.base)
	}
	if b := post("tools", object{}, 200); !strings.Contains(b, "Claude Pro") {
		t.Fatal(b)
	}
	var choice struct{ Path string }
	if json.Unmarshal([]byte(post("browse", object{}, 200)), &choice) != nil || choice.Path != dir {
		t.Fatal("wrong folder selected")
	}
	if b := f.send("/admin/projects", "", nil, 200); !strings.Contains(b, `"projects":[]`) {
		t.Fatal("browsing should not save")
	}
	const secret = "do-not-return-file-text"
	if err := os.WriteFile(filepath.Join(dir, "guide.md"), []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	var record struct{ Project projects.Project }
	if json.Unmarshal([]byte(post("open", object{"path": dir}, 200)), &record) != nil || record.Project.ID == "" || !record.Project.Available {
		t.Fatal("missing project")
	}
	id := record.Project.ID
	b := post("entries", object{"id": id}, 200)
	if !strings.Contains(b, "guide.md") || strings.Contains(b, secret) {
		t.Fatal("incorrect folder preview")
	}
	post("create", object{"parent": dir, "name": "another project"}, 200)
	if calls.Load() != 0 {
		t.Fatal("preview launched an agent")
	}
	post("launch", object{"id": id, "tool": "claude"}, 200)
	if calls.Load() != 1 {
		t.Fatal("expected one interactive session")
	}
	if state := f.state(); len(state.Receipts) != 0 || state.Pinned != "demo" || !state.LocalOnly {
		t.Fatal("independent launcher changed gateway")
	}
	post("forget", object{"id": id}, 200)
	post("entries", object{"id": id}, 409)
	if body, err := os.ReadFile(filepath.Join(dir, "guide.md")); err != nil || string(body) != secret {
		t.Fatal("project contents modified")
	}
}

func TestProjectReplacedBeforeLaunch(t *testing.T) {
	f := setup(t, t.TempDir())
	f.projects.launch = func(string, string) error { t.Error("opened replacement folder"); return nil }
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	p, err := f.projects.folders.Create(t.TempDir(), "project")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p.Path, p.Path+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p.Path, 0700); err != nil {
		t.Fatal(err)
	}
	f.send("/admin/projects/launch", "", object{"tool": "codex", "id": p.ID}, 409, "Origin", f.base)
}
