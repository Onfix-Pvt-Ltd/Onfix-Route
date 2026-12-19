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
)

func TestPairProjectApprovals(t *testing.T) {
	f := setup(t, t.TempDir())
	root := t.TempDir()
	dir := filepath.Join(root, "SmartServe")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	project, err := f.projects.folders.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.projects.folders.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := project.ID
	post := func(op string, data any, code int) string {
		return f.send("/admin/projects/pair-"+op, "", data, code, "Origin", f.base)
	}
	var checks, starts atomic.Int32
	f.projects.pairCheck = func(ctx context.Context, path string) (codingtools.PairStatus, error) {
		checks.Add(1)
		if path != dir {
			t.Error("wrong project")
		}
		return codingtools.PairStatus{Ready: true, Plugin: "ready"}, nil
	}
	f.projects.pairStart = func(ctx context.Context, path, action string, valid func() bool) error {
		starts.Add(1)
		if path != dir || action != "challenge" || !valid() {
			t.Error("wrong or stale confirmation")
		}
		return nil
	}
	const endpoint = "/admin/projects/pair-review"
	in := object{"id": id, "action": "challenge"}
	f.send(endpoint, f.admin, in, 403, "Origin", f.base)
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	f.send(endpoint, "", in, 403, "Origin", "https://untrusted.invalid")
	f.send(endpoint, "", in, 403, "Origin", f.base, "Sec-Fetch-Site", "cross-site")
	post("review", object{"id": id, "action": "launch"}, 400)
	post("review", object{"id": id, "action": "install", "args": "-y"}, 400)
	post("review", object{"id": id, "action": "review", "path": dir}, 400)
	post("review", object{"id": id, "action": "delegate", "task": "hello"}, 400)
	post("check", in, 400)
	post("check", object{"id": "unknown"}, 409)
	post("start", in, 400)
	if checks.Load() != 0 || starts.Load() != 0 {
		t.Fatal("unexpected tool operation")
	}
	if s := post("check", object{"id": id}, 200); !strings.Contains(s, `"ready":true`) || checks.Load() != 1 {
		t.Fatal("missing checks")
	}
	prepare := func() string {
		var review struct{ Token string }
		if json.Unmarshal([]byte(post("review", in, 200)), &review) != nil || review.Token == "" {
			t.Fatal("no review token")
		}
		return review.Token
	}
	token := prepare()
	ok := object{"id": id, "action": "challenge", "token": token}
	post("start", object{"id": id, "action": "install", "token": token}, 409)
	post("start", object{"id": other.ID, "action": "challenge", "token": token}, 409)
	f.send("/admin/studio/run", "", object{"id": id, "token": token}, 409, "Origin", f.base)
	f.send("/admin/studio/reject", "", object{"id": id, "token": token}, 200, "Origin", f.base)
	post("start", ok, 409)
	ok["token"] = prepare()
	f.send("/admin/logout", "", object{}, 200)
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	post("start", ok, 409)
	if starts.Load() != 0 {
		t.Fatal("launch without approval")
	}
	ok["token"] = prepare()
	post("start", ok, 200)
	post("start", ok, 409)
	ok["token"] = prepare()
	if err := os.Rename(dir, filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	post("start", ok, 409)
	if s := f.state(); starts.Load() != 1 || !s.LocalOnly || s.Pinned != "demo" || len(s.Receipts) != 0 {
		t.Fatal("session replay or changed routing state")
	}
}
