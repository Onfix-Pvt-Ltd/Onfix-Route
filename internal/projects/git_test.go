package projects

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitReviewedWorkflow(t *testing.T) {
	if _, e := exec.LookPath("git"); e != nil {
		t.Skip("requires git")
	}
	ctx := context.Background()
	s := New(t.TempDir())
	p, e := s.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	status := func() GitStatus {
		t.Helper()
		st, e := s.GitStatus(ctx, p.ID)
		if e != nil {
			t.Fatal(e)
		}
		return st
	}
	apply := func(op GitOperation) {
		t.Helper()
		op.Version = status().Version
		if e := s.GitApply(ctx, p.ID, op); e != nil {
			t.Fatalf("%s: %v", op.Action, e)
		}
	}
	write := func(path, txt string) {
		t.Helper()
		if e := os.WriteFile(filepath.Join(p.Path, path), []byte(txt), 0600); e != nil {
			t.Fatal(e)
		}
	}
	apply(GitOperation{Action: "init"})
	write("readme.txt", "initial")
	st := status()
	if len(st.Files) != 1 || st.Files[0].Blocked != "" || st.Files[0].Staged {
		t.Fatal(st)
	}
	write("readme.txt", "reviewed")
	if e := s.GitApply(ctx, p.ID, GitOperation{Action: "stage", Path: "readme.txt", Version: st.Version}); !errors.Is(e, ErrRevision) {
		t.Fatalf("stale: %v", e)
	}
	apply(GitOperation{Action: "stage", Path: "readme.txt"})
	apply(GitOperation{Action: "unstage", Path: "readme.txt"})
	apply(GitOperation{Action: "stage", Path: "readme.txt"})
	write("readme.txt", "newer")
	before, after, e := s.GitDiff(ctx, p.ID, "readme.txt", false)
	if e != nil || before != "reviewed" || after != "newer" {
		t.Fatal(before, after, e)
	}
	before, after, e = s.GitDiff(ctx, p.ID, "readme.txt", true)
	if e != nil || before != "" || after != "reviewed" {
		t.Fatal(before, after, e)
	}
	apply(GitOperation{Action: "commit", Message: "Baseline", Author: "Tester", Email: "test@example.org"})
	st = status()
	if len(st.Recent) != 1 || st.Recent[0].Subject != "Baseline" || len(st.Files) != 1 || st.Files[0].Staged {
		t.Fatal(st)
	}
	apply(GitOperation{Action: "stage", Path: "readme.txt"})
	write("readme.txt", "draft")
	apply(GitOperation{Action: "branch", Branch: "work/topic"})
	st = status()
	if st.Branch != "work/topic" || len(st.Files) != 2 {
		t.Fatal(st)
	}
	before, after, e = s.GitDiff(ctx, p.ID, "readme.txt", false)
	if e != nil || before != "newer" || after != "draft" {
		t.Fatal("creating a branch lost work", before, after, e)
	}
	if e := s.GitApply(ctx, p.ID, GitOperation{Action: "switch", Branch: "main", Version: st.Version}); e == nil {
		t.Fatal("switched to another branch with pending edits")
	}
	apply(GitOperation{Action: "unstage", Path: "readme.txt"})
	write("readme.txt", "reviewed")
	apply(GitOperation{Action: "switch", Branch: "main"})
	apply(GitOperation{Action: "origin", Origin: "https://github.com/example/project"})
	if status().Origin != "https://github.com/example/project.git" {
		t.Fatal(status())
	}
	write(".env", "secret")
	st = status()
	if len(st.Files) != 1 || st.Files[0].Blocked == "" {
		t.Fatal(st)
	}
	if e := s.GitApply(ctx, p.ID, GitOperation{Action: "stage", Path: ".env", Version: st.Version}); e == nil {
		t.Fatal("staged hidden path")
	}
	cfg := filepath.Join(p.Path, ".git", "config")
	f, e := os.OpenFile(cfg, os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	_, e = f.WriteString("\n[include]\n path = other.conf\n")
	f.Close()
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.GitStatus(ctx, p.ID); !errors.Is(e, errGitLayout) {
		t.Fatal("unsafe config", e)
	}
}

func TestGitPushCurrentBranchAndUpstream(t *testing.T) {
	git, e := exec.LookPath("git")
	if e != nil {
		t.Skip("requires git")
	}
	install := signedInstall()
	if install.git == "" {
		install = gitInstall{git: git, searchPath: filepath.Dir(git)}
	}
	install.helper = ""
	home := t.TempDir()
	checkout := t.TempDir()
	remote := t.TempDir()
	run := func(dir string, args ...string) (string, error) {
		cmd := isolatedGitCommand(context.Background(), install, home, args...)
		cmd.Dir = dir
		// The fixture connects only to the loopback receive-pack server.
		cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=http")
		out, e := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), e
	}
	must := func(dir string, args ...string) string {
		t.Helper()
		out, e := run(dir, args...)
		if e != nil {
			t.Fatalf("%s: %s (%v)", args[0], out, e)
		}
		return out
	}
	must(remote, "init", "--bare", "--template=", "--initial-branch=main")
	must(checkout, "init", "--template=", "--initial-branch=main")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A minimal smart HTTP receiver keeps the fixture offline and avoids
		// spawning a platform shell for Git local transport.
		args := []string{"receive-pack", "--stateless-rpc"}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/info/refs" && r.URL.Query().Get("service") == "git-receive-pack":
			w.Header().Set("Content-Type", "application/x-git-receive-pack-advertisement")
			io.WriteString(w, "001f# service=git-receive-pack\n0000")
			args = append(args, "--advertise-refs")
		case r.Method == http.MethodPost && r.URL.Path == "/git-receive-pack":
			w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
		default:
			http.NotFound(w, r)
			return
		}
		cmd := isolatedGitCommand(r.Context(), install, home, append(args, remote)...)
		cmd.Dir = home
		cmd.Stdin = r.Body
		cmd.Stdout = w
		if e := cmd.Run(); e != nil {
			t.Errorf("receive-pack: %v", e)
		}
	}))
	defer server.Close()
	must(checkout, "remote", "add", "origin", server.URL)
	commit := func(subject string) {
		t.Helper()
		must(checkout, "-c", "user.name=Tester", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", subject)
	}
	commit("Base")
	must(checkout, "switch", "-c", "topic")
	commit("First")
	head := must(checkout, "rev-parse", "HEAD")
	commit("Second")
	must(checkout, gitPushArgs("topic", head)...)
	must(checkout, gitTrackArgs("topic")...)
	if got := must(checkout, "rev-parse", "--abbrev-ref", "@{upstream}"); got != "origin/topic" {
		t.Fatalf("upstream %q", got)
	}
	if got := must(remote, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads"); got != "refs/heads/topic "+head {
		t.Fatalf("unexpected remote refs %s", got)
	}
	must(checkout, gitPushArgs("topic", must(checkout, "rev-parse", "HEAD"))...)
	pushed := must(remote, "rev-parse", "refs/heads/topic")
	if pushed == head {
		t.Fatal("second reviewed push did not advance the remote")
	}
	must(checkout, "switch", "main")
	commit("Divergent")
	must(checkout, "branch", "-f", "topic", "HEAD")
	must(checkout, "switch", "topic")
	out, e := run(checkout, gitPushArgs("topic", must(checkout, "rev-parse", "HEAD"))...)
	if e == nil || !strings.Contains(gitPushError(out).Error(), "newer commits") {
		t.Fatalf("expected fast-forward rejection, got %s (%v)", out, e)
	}
	if got := must(remote, "rev-parse", "refs/heads/topic"); got != pushed {
		t.Fatalf("rejected push moved topic to %s", got)
	}
}
