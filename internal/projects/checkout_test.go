package projects

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckoutApproval(t *testing.T) {
	dir := t.TempDir()
	makeDir := func(path string) {
		t.Helper()
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(dir, "nested")
	makeDir(sub)
	p := Project{Path: sub, Available: true}
	original, err := p.Checkout()
	if err != nil || original.Label != "" {
		t.Fatalf("plain folder: %+v %v", original, err)
	}
	meta := filepath.Join(dir, ".git")
	makeDir(meta)
	if _, err := p.Checkout(); err == nil {
		t.Fatal("missing HEAD accepted")
	}
	write(filepath.Join(meta, "HEAD"), "ref: refs/heads/release/test\r\n")
	branch, err := p.Checkout()
	if err != nil || branch.Label != "release/test" || branch == original {
		t.Fatalf("nested branch: %+v %v", branch, err)
	}
	if again, err := p.Checkout(); err != nil || again != branch {
		t.Fatal("stable checkout changed")
	}
	// A linked worktree on a branch with the same name is a different approval.
	linked := filepath.Join(meta, "worktrees", "demo")
	makeDir(linked)
	write(filepath.Join(linked, "HEAD"), "ref: refs/heads/release/test\n")
	pointer := filepath.Join(sub, ".git")
	write(pointer, "gitdir: ../.git/worktrees/demo\n")
	wt, err := p.Checkout()
	if err != nil || wt == branch || wt.Label != branch.Label {
		t.Fatalf("linked worktree: %+v %v", wt, err)
	}
	for _, length := range []int{40, 64} {
		write(filepath.Join(linked, "HEAD"), strings.Repeat("a", length)+"\n")
		current, err := p.Checkout()
		if err != nil || current.Label != "Detached · aaaaaaaaaaaa" || current == wt {
			t.Fatal("invalid detached state")
		}
		wt = current
	}
	for _, bad := range []string{"", "ref: refs/tags/foo", "ref: refs/heads/hello\nmore", "ref: refs/heads/\x00", "refs/heads/foo", strings.Repeat("a", 4097)} {
		write(filepath.Join(linked, "HEAD"), bad)
		if _, err := p.Checkout(); err == nil {
			t.Fatal("accepted invalid HEAD")
		}
	}
	write(pointer, "gitdir: ..\n")
	write(filepath.Join(dir, "HEAD"), strings.Repeat("b", 40))
	if _, err := p.Checkout(); err == nil {
		t.Fatal("followed unrelated pointer")
	}
}
