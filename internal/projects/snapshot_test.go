package projects

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotBoundaries(t *testing.T) {
	store, p := editorFixture(t)
	write := func(name, text string) {
		file := filepath.Join(p.Path, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("src/app.go", "package main\r\n")
	write("empty.txt", "")
	write(".git/HEAD", "ref: refs/heads/main\n")
	write(".env", "sensitive")
	write("src/credentials.json", "sensitive")
	write("node_modules/dep/index.js", "ignored")
	write("big.txt", strings.Repeat("x", MaxDocumentBytes+1))
	write("image.bin", "\x00binary")
	write("original.txt", "one link")
	linked := os.Link(filepath.Join(p.Path, "original.txt"), filepath.Join(p.Path, "copy.txt")) == nil
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, "file.txt"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	os.Symlink(external, filepath.Join(p.Path, "linked"))
	snapshot, err := store.Snapshot(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	size := 2
	if !linked {
		size++
	}
	if len(snapshot.Files) != size || snapshot.Files["src/app.go"].Text != "package main\n" || snapshot.Files["empty.txt"].Revision == "" || !snapshot.Partial() {
		t.Fatal("unexpected snapshot coverage")
	}
	if !snapshot.Missing("src/gone.js") || snapshot.Missing("src/app.go") || snapshot.Missing("image.bin") || snapshot.Missing("big.txt") || linked && snapshot.Missing("copy.txt") {
		t.Fatal("unknown path treated as absent")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = store.Snapshot(ctx, p.ID); err == nil {
		t.Fatal("cancelled scan")
	}
	backup := filepath.Join(t.TempDir(), "moved")
	if err = os.Rename(p.Path, backup); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(p.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = store.Snapshot(t.Context(), p.ID); err == nil {
		t.Fatal("replaced project")
	}
}

func TestSnapshotCoverage(t *testing.T) {
	s := &Snapshot{unknown: map[string]bool{"src/private": true}}
	if s.Missing("src/private/nested/file.js") || !s.Missing("src/private2/file.js") {
		t.Fatal("partial subtree coverage")
	}
	s.unknown[""] = true
	if s.Missing("other.txt") {
		t.Fatal("partial root treated as complete")
	}
}
