package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"llmr.local/internal/atlassian"
	"llmr.local/internal/projects"
)

type remoteFake func(*http.Request) (*http.Response, error)

func (f remoteFake) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSourceControlReview(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("requires Git")
	}
	s := setupStudio(t)
	s.c.Timeout = 30 * time.Second
	state := func() projects.GitStatus {
		var st projects.GitStatus
		if err := json.Unmarshal([]byte(s.post("git-status", object{}, 200)), &st); err != nil || st.Version == "" {
			t.Fatal("bad status")
		}
		return st
	}
	base := state()
	s.post("git-index", object{"version": base.Version, "action": "commit"}, 400)
	in := object{"action": "init", "branch": "main", "version": base.Version}
	k := s.review("git-preview", in)
	s.post("git-apply", object{"token": k, "branch": "oops"}, 400)
	s.post("apply", object{"token": k}, 409)
	old := s.c.Jar
	s.c.Jar, _ = cookiejar.New(nil)
	s.send("/admin/login", "", object{"token": s.admin}, 200)
	s.post("git-apply", object{"token": k}, 409)
	s.c.Jar = old
	s.post("git-apply", object{"token": k}, 200)
	s.post("git-apply", object{"token": k}, 409)
	file := filepath.Join(s.project.Path, "app.js")
	write := func(text string) {
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first\n")
	st := state()
	write("other\n")
	stage := object{"action": "stage", "path": "app.js", "version": st.Version}
	s.post("git-index", stage, 409)
	s.post("git-diff", object{"path": "app.js", "staged": false, "version": st.Version}, 409)
	stage["version"] = state().Version
	s.post("git-index", stage, 200)
	st = state()
	if len(st.Files) != 1 || !st.Files[0].Staged {
		t.Fatal("expected staged file")
	}
	c := object{"action": "commit", "version": st.Version, "author": "LLMR Test", "email": "test@example.invalid", "message": "First commit"}
	k = s.review("git-preview", c)
	write("late edit\n")
	s.post("git-apply", object{"token": k}, 409)
	if state().Head != "" {
		t.Fatal("stale commit applied")
	}
	write("other\n")
	c["version"] = state().Version
	s.post("git-apply", object{"token": s.review("git-preview", c)}, 200)
	st = state()
	if st.Head == "" || len(st.Files) > 0 {
		t.Fatal("commit missing")
	}
	for _, input := range []object{{"action": "branch", "branch": "feature/seat"}, {"action": "origin", "origin": "https://github.com/example/dining"}} {
		input["version"] = st.Version
		s.post("git-apply", object{"token": s.review("git-preview", input)}, 200)
		st = state()
	}
	// Preview and reject never touch GitHub, including push and PR.
	calls := 0
	s.github.Transport = remoteFake(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Header.Get("Authorization") != "Bearer fake-pat" {
			t.Error("incorrect authorization")
		}
		code, data := 200, `{"commit":{"sha":"`+st.Head+`"}}`
		if req.Method == "POST" {
			code, data = 201, `{"number":23}`
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	k = s.review("git-preview", object{"action": "push", "version": st.Version})
	s.post("reject", object{"token": k}, 200)
	s.post("git-apply", object{"token": k}, 409)
	pr := object{"action": "pr", "version": st.Version, "base": "main", "title": "Review seating", "draft": true}
	k = s.review("git-preview", pr)
	if calls != 0 {
		t.Fatal("premature GitHub request")
	}
	result := s.post("git-apply", object{"token": k, "github_token": "fake-pat"}, 200)
	if !strings.Contains(result, "https://github.com/example/dining/pull/23") || strings.Contains(result, "fake-pat") || calls != 2 {
		t.Fatal("PR request")
	}
	s.post("git-apply", object{"token": k, "github_token": "fake-pat"}, 409)
	if calls != 2 || len(s.state().Receipts) != 0 {
		t.Fatal("unexpected repeat or provider request")
	}
}

type fixtureAtlas struct{}

func (fixtureAtlas) Connect(context.Context) (atlassian.Account, error) {
	return atlassian.Account{Site: "https://demo.atlassian.net", Name: "Demo"}, nil
}
func (fixtureAtlas) Read(_ context.Context, kind, id string) (atlassian.Item, error) {
	return atlassian.Item{Kind: kind, ID: id, Title: "Fix availability"}, nil
}
func (f fixtureAtlas) Search(ctx context.Context, kind, _ string) ([]atlassian.Item, error) {
	v, e := f.Read(ctx, kind, "TEST-7")
	return []atlassian.Item{v}, e
}

func TestAtlasBrowserSession(t *testing.T) {
	s := setupStudio(t)
	s.newAtlas = func(site, email, token string) (atlasReader, error) { return fixtureAtlas{}, nil }
	login := object{"site": "demo", "email": "test@example.invalid", "token": "secret-value"}
	find := object{"kind": "jira", "query": ""}
	s.post("atlassian-search", find, 409)
	s.send("/admin/studio/atlassian-connect", "", login, 403, "Origin", "https://another.invalid")
	if got := s.post("atlassian-connect", login, 200); strings.Contains(got, "secret-value") || !strings.Contains(got, "Demo") {
		t.Fatal("account response")
	}
	if !strings.Contains(s.post("atlassian-search", find, 200), "TEST-7") {
		t.Fatal("search")
	}
	s.post("atlassian-read", object{"kind": "confluence", "key": "1234"}, 200)
	s.post("atlassian-search", object{"kind": "jira", "token": "no"}, 400)
	old := s.c.Jar
	s.c.Jar, _ = cookiejar.New(nil)
	s.send("/admin/login", "", object{"token": s.admin}, 200)
	if !strings.Contains(s.post("atlassian-status", object{}, 200), `"connected":false`) {
		t.Fatal("account crossed sessions")
	}
	s.post("atlassian-search", find, 409)
	s.c.Jar = old
	s.post("atlassian-disconnect", object{}, 200)
	s.post("atlassian-read", object{"kind": "jira", "key": "TEST-7"}, 409)
	s.post("atlassian-connect", login, 200)
	raw := s.send("/admin/state", s.admin, nil, 200)
	if strings.Contains(raw, "secret-value") || strings.Contains(raw, "TEST-7") {
		t.Fatal("private data in dashboard state")
	}
	s.send("/admin/logout", "", object{}, 200)
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	if len(s.atlas) > 0 {
		t.Fatal("connection retained after sign out")
	}
}
