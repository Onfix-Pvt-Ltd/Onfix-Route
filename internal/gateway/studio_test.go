package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/projects"
)

type studioFixture struct {
	*fixture
	project projects.Project
}

func setupStudio(t *testing.T) *studioFixture {
	f := setup(t, t.TempDir())
	project, e := f.projects.folders.Create(t.TempDir(), "Studio example")
	if e != nil {
		t.Fatal(e)
	}
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	return &studioFixture{f, project}
}
func (s *studioFixture) post(op string, v object, status int) string {
	s.t.Helper()
	if _, ok := v["id"]; !ok {
		v["id"] = s.project.ID
	}
	return s.send("/admin/studio/"+op, "", v, status, "Origin", s.base)
}
func (s *studioFixture) review(op string, v object) string {
	s.t.Helper()
	raw := s.post(op, v, 200)
	var data struct{ Token string }
	if json.Unmarshal([]byte(raw), &data) != nil || data.Token == "" {
		s.t.Fatal("review token missing")
	}
	return data.Token
}

func TestStudioRequiresDashboard(t *testing.T) {
	f := setup(t, t.TempDir())
	for _, op := range []string{"list", "read", "changes", "change-diff", "preview", "command", "run", "apply", "reject"} {
		path := "/admin/studio/" + op
		f.send(path, "", object{}, 401)
		f.send(path, f.store.key, object{}, 401)
		f.send(path, f.admin, object{}, 403, "Origin", f.base)
	}
	f.send("/admin/login", "", object{"token": f.admin}, 200)
	f.send("/admin/studio/list", "", object{}, 403)
	f.send("/admin/studio/command", "", object{"command": "echo sample"}, 403, "Origin", "https://elsewhere.invalid")
	f.send("/admin/studio/command", "", object{}, 403, "Origin", f.base, "Sec-Fetch-Site", "cross-site")
	f.send("/admin/studio/info", "", nil, 200)
	f.send("/admin/studio/apply", "", nil, 404)
}

func TestStudioApprovalIdentity(t *testing.T) {
	s := setupStudio(t)
	file := filepath.Join(s.project.Path, "notes.md")
	v := object{"path": "notes.md", "text": "one\n", "revision": ""}
	s.post("preview", object{"path": "notes.md", "revision": ""}, 400)
	s.post("preview", object{"path": "../notes.md", "revision": "", "text": "outside"}, 409)
	k := s.review("preview", v)
	s.post("apply", object{"token": k, "text": "forged"}, 400)
	s.post("apply", object{"token": k, "id": "other"}, 409)
	s.post("run", object{"token": k}, 409)
	old := s.c.Jar
	s.c.Jar, _ = cookiejar.New(nil)
	s.send("/admin/login", "", object{"token": s.admin}, 200)
	s.post("apply", object{"token": k}, 409)
	s.c.Jar = old
	s.post("reject", object{"token": k}, 200)
	s.post("apply", object{"token": k}, 409)
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("review or reject wrote a file")
	}
	k = s.review("preview", v)
	var created projects.Document
	if json.Unmarshal([]byte(s.post("apply", object{"token": k}, 200)), &created) != nil || created.Text != "one\n" || created.Revision == "" {
		t.Fatal("save response")
	}
	s.post("apply", object{"token": k}, 409)
	if b, e := os.ReadFile(file); e != nil || string(b) != created.Text {
		t.Fatal("unexpected file contents")
	}
	s.post("preview", v, 409)
	v["revision"] = created.Revision
	v["text"] = "two\n"
	k = s.review("preview", v)
	if e := os.WriteFile(file, []byte("edited outside"), 0600); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(s.post("apply", object{"token": k}, 409), "stale_file") {
		t.Fatal("stale overwrite allowed")
	}
	if b, _ := os.ReadFile(file); string(b) != "edited outside" {
		t.Fatal("external edit lost")
	}
	if s.state().Pinned != "demo" || len(s.state().Receipts) > 0 {
		t.Fatal("local work leaked into gateway")
	}
}

func TestStudioParentChanged(t *testing.T) {
	s := setupStudio(t)
	folder := filepath.Join(s.project.Path, "src")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	k := s.review("preview", object{"path": "src/new.txt", "revision": "", "text": "file"})
	if err := os.Rename(folder, folder+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	s.post("apply", object{"token": k}, 409)
	if _, err := os.Stat(filepath.Join(folder, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("new parent received write")
	}
}

func TestStudioReviewLifetime(t *testing.T) {
	s := setupStudio(t)
	s.post("command", object{"command": "echo \u202etest"}, 400)
	k := s.review("command", object{"command": "echo hello"})
	s.studio.mu.Lock()
	s.studio.reviews[k].expires = time.Now().Add(-time.Second)
	s.studio.mu.Unlock()
	s.post("run", object{"token": k}, 409)
	k = s.review("command", object{"command": "echo hello"})
	s.send("/admin/logout", "", object{}, 200)
	s.studio.mu.Lock()
	left := len(s.studio.reviews)
	s.studio.mu.Unlock()
	if left != 0 {
		t.Fatal("a review survived logout")
	}
	s.send("/admin/login", "", object{"token": s.admin}, 200)
	s.post("run", object{"token": k}, 409)
	k = s.review("command", object{"command": "echo hello"})
	s.send("/admin/projects/forget", "", object{"id": s.project.ID}, 200, "Origin", s.base)
	s.post("run", object{"token": k}, 409)
}

func TestStudioReviewOnceConcurrent(t *testing.T) {
	var desk studioDesk
	defer desk.revoke("", "")
	k := desk.issue(&studioReview{owner: "a", project: "p", action: "run"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	var ok atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := desk.take("a", "p", "run", k, cancel); e == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 1 {
		t.Fatal("approval reuse")
	}
	k = desk.issue(&studioReview{owner: "b", project: "p", action: "apply"})
	if _, e := desk.take("b", "p", "apply", k, cancel); !errors.Is(e, errActive) {
		t.Fatal("write while running")
	}
	desk.revoke("a", "")
	if ctx.Err() == nil {
		t.Fatal("logout did not stop running command")
	}
}

func TestStudioTerminalStream(t *testing.T) {
	s := setupStudio(t)
	s.c.Timeout = 20 * time.Second
	cmd := "printf 'studio output'; exit 7"
	if runtime.GOOS == "windows" {
		cmd = "Write-Output 'studio output'; exit 7"
	}
	k := s.review("command", object{"command": cmd})
	s.post("run", object{"token": k, "command": "echo wrong"}, 400)
	s.post("apply", object{"token": k}, 409)
	frames := s.post("run", object{"token": k}, 200)
	if !strings.Contains(frames, "studio output") || !strings.Contains(frames, "\"exit_code\":7") {
		t.Fatal(frames)
	}
	s.post("run", object{"token": k}, 409)
	if len(s.state().Receipts) != 0 {
		t.Fatal("command created receipt")
	}
}

func TestStudioDisconnect(t *testing.T) {
	s := setupStudio(t)
	s.c.Timeout = 15 * time.Second
	script := "sleep 25"
	if runtime.GOOS == "windows" {
		script = "Start-Sleep -Seconds 25"
	}
	k := s.review("command", object{"command": script})
	data, _ := json.Marshal(object{"id": s.project.ID, "token": k})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	req, _ := http.NewRequestWithContext(ctx, "POST", s.base+"/admin/studio/run", strings.NewReader(string(data)))
	req.Header.Set("Origin", s.base)
	req.Header.Set("Content-Type", "application/json")
	res, err := s.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(res.Body, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	stop()
	res.Body.Close()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		s.studio.mu.Lock()
		n := len(s.studio.running)
		s.studio.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("command still running after browser disconnect")
}

func TestStudioDiff(t *testing.T) {
	invisible, err := reviewDiff("", "a\u202Eb\u2028c\n")
	if err != nil || invisible["diff"].([]reviewLine)[0].Text != "a⟨U+202E⟩b⟨U+2028⟩c" {
		t.Fatal("invisible characters in review", invisible, err)
	}
	for _, tc := range []struct {
		before, after string
		add, remove   int
	}{
		{"", "", 0, 0}, {"", "first\n", 1, 0}, {"first", "first\n", 1, 1},
		{"a\nb\nc\n", "a\nx\nc\nd\n", 2, 1}, {"a\nb\n", "", 0, 2},
		{"old\n" + strings.Repeat("keep\n", 200) + "b\n", "new\n" + strings.Repeat("keep\n", 200) + "c\n", 2, 2},
	} {
		diff, e := reviewDiff(tc.before, tc.after)
		if e != nil || diff["added"] != tc.add || diff["removed"] != tc.remove {
			t.Fatal(diff, e)
		}
		if len(diff["diff"].([]reviewLine)) > 20 {
			t.Fatal("did not collapse unchanged region")
		}
	}
	if _, err := reviewDiff("", strings.Repeat("x\n", 9000)); err == nil {
		t.Fatal("oversized diff was silently truncated")
	}
}
