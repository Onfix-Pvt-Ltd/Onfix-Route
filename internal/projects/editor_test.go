package projects

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func editorFixture(t *testing.T) (*Store, Project) {
	t.Helper()
	s := New(t.TempDir())
	p, e := s.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return s, p
}

func TestEditorNestedSaveAndCreate(t *testing.T) {
	s, p := editorFixture(t)
	if e := os.Mkdir(filepath.Join(p.Path, "src"), 0700); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(p.Path, "src", "app.txt")
	original := "\uFEFFfirst\r\nlast\r\n"
	if e := os.WriteFile(file, []byte(original), 0750); e != nil {
		t.Fatal(e)
	}
	mode, e := os.Stat(file)
	if e != nil {
		t.Fatal(e)
	}
	entries, e := s.Browse(p.ID, "src")
	if e != nil || !slices.Equal(entries, []Entry{{"app.txt", false}}) {
		t.Fatal(entries, e)
	}
	doc, e := s.ReadFile(p.ID, "src/app.txt")
	if e != nil || doc.Text != "first\nlast\n" || doc.Path != "src/app.txt" || doc.Revision == "" {
		t.Fatal(doc, e)
	}
	reviewed, e := s.CheckEdit(p.ID, doc.Path, doc.Revision, "a\nb\nc\n")
	if e != nil || reviewed != doc {
		t.Fatal(reviewed, e)
	}
	if raw, e := os.ReadFile(file); e != nil || string(raw) != original {
		t.Fatal("review wrote to disk", e)
	}
	saved, e := s.SaveFile(p.ID, doc.Path, doc.Revision, "a\nb\nc\n")
	if e != nil || saved.Text != "a\nb\nc\n" || saved.Revision == doc.Revision {
		t.Fatal(saved, e)
	}
	if raw, e := os.ReadFile(file); e != nil || string(raw) != "\uFEFFa\r\nb\r\nc\r\n" {
		t.Fatal("format changed", e)
	}
	if now, e := os.Stat(file); e != nil || mode.Mode() != now.Mode() {
		t.Fatal("permissions changed", e)
	}
	if _, e = s.SaveFile(p.ID, doc.Path, doc.Revision, "stale"); !errors.Is(e, ErrRevision) {
		t.Fatal(e)
	}
	fresh, e := s.CheckEdit(p.ID, "src/new.txt", "", "create")
	if e != nil || fresh != (Document{Path: "src/new.txt"}) {
		t.Fatal(fresh, e)
	}
	if _, e = os.Stat(filepath.Join(p.Path, "src", "new.txt")); !os.IsNotExist(e) {
		t.Fatal("review created file", e)
	}
	if _, e = s.SaveFile(p.ID, fresh.Path, "", "create"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.SaveFile(p.ID, fresh.Path, "", "overwrite"); !errors.Is(e, ErrRevision) {
		t.Fatal(e)
	}
	if _, e = s.SaveFile(p.ID, "missing/new.txt", "", "x"); e == nil {
		t.Fatal("created missing folder")
	}
}

func TestEditorRejectsUnsafeInputs(t *testing.T) {
	s, p := editorFixture(t)
	for _, name := range []string{"", "../x", "a/../x", "a//b", "a/", "/x", "D:/x", `a\b`, `\\server\share`, "auth.json", "src/.env", "cert.key", "private.pem", "credentials/a", "Node_Modules/child", "aux.txt", "CoM¹.txt", "NUL .foo", "x:ads", "control.json"} {
		if _, e := s.CheckEdit(p.ID, name, "", "ok"); e == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, bad := range []string{"\x00", "a\x1bb", "\xff", strings.Repeat("x", MaxDocumentBytes+1)} {
		if _, e := s.CheckEdit(p.ID, "new.txt", "", bad); e == nil {
			t.Error("accepted invalid content")
		}
		if e := os.WriteFile(filepath.Join(p.Path, "bin"), []byte(bad), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := s.ReadFile(p.ID, "bin"); e == nil {
			t.Error("read invalid file")
		}
	}
	if _, e := s.Browse("unknown", ""); e == nil {
		t.Fatal("accepted unregistered folder")
	}
	if e := os.Rename(p.Path, p.Path+".old"); e != nil {
		t.Fatal(e)
	}
	defer os.Rename(p.Path+".old", p.Path)
	if e := os.Mkdir(p.Path, 0700); e != nil {
		t.Fatal(e)
	}
	defer os.Remove(p.Path)
	if _, e := s.SaveFile(p.ID, "new.txt", "", "bad"); !errors.Is(e, errChanged) {
		t.Fatal(e)
	}
}

func TestEditorHardLinks(t *testing.T) {
	s, p := editorFixture(t)
	other := filepath.Join(t.TempDir(), "fixture")
	if e := os.WriteFile(other, []byte("fixture"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(other, filepath.Join(p.Path, "alias")); e != nil {
		t.Skip(e)
	}
	if _, e := s.ReadFile(p.ID, "alias"); e == nil {
		t.Fatal("read a hard link")
	}
	if items, e := s.Browse(p.ID, ""); e != nil || len(items) != 0 {
		t.Fatal(items, e)
	}
}
func TestEditorSymlinks(t *testing.T) {
	s, p := editorFixture(t)
	if e := os.Symlink(t.TempDir(), filepath.Join(p.Path, "link")); e != nil {
		if runtime.GOOS == "windows" {
			t.Skip(e)
		}
		t.Fatal(e)
	}
	if _, e := s.Browse(p.ID, "link"); e == nil {
		t.Fatal("listed linked directory")
	}
	if _, e := s.SaveFile(p.ID, "link/new", "", "bad"); e == nil {
		t.Fatal("wrote via directory link")
	}
}

func TestConcurrentEditorSave(t *testing.T) {
	s, p := editorFixture(t)
	start, e := s.SaveFile(p.ID, "same.txt", "", "start")
	if e != nil {
		t.Fatal(e)
	}
	result := make(chan error, 2)
	for _, v := range []string{"a", "b"} {
		go func() { _, e := s.SaveFile(p.ID, start.Path, start.Revision, v); result <- e }()
	}
	a, b := <-result, <-result
	if !(a == nil && errors.Is(b, ErrRevision) || b == nil && errors.Is(a, ErrRevision)) {
		t.Fatal(a, b)
	}
}

func TestReviewedCreationRejectsReplacedParent(t *testing.T) {
	s, p := editorFixture(t)
	parent := filepath.Join(p.Path, "src")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := s.EditParentIdentity(p.ID, "src/new.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CheckEdit(p.ID, "src/new.txt", "", "text"); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(parent, parent+".old"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveReviewed(p.ID, "src/new.txt", "", "text", identity); !errors.Is(err, ErrRevision) {
		t.Fatalf("got %v for replaced parent", err)
	}
	if _, err = os.Stat(filepath.Join(parent, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("saved to the replacement parent", err)
	}
}

func TestEditorReadOnlyAndDeleted(t *testing.T) {
	s, p := editorFixture(t)
	file := filepath.Join(p.Path, "keep.txt")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := s.ReadFile(p.ID, "keep.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0444); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CheckEdit(p.ID, doc.Path, doc.Revision, "new"); err == nil {
		t.Fatal("permitted a read-only edit")
	}
	if err := os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveFile(p.ID, doc.Path, doc.Revision, "new"); !errors.Is(err, ErrRevision) {
		t.Fatal("deleted file", err)
	}
}

func TestEditorMixedLineEndings(t *testing.T) {
	const raw = "\uFEFFone\rtwo\nthree\r\nfour"
	base := diskDocument{Document: documentFromBytes("mixed.txt", raw), raw: raw}
	if base.Text != "one\ntwo\nthree\nfour" {
		t.Fatalf("viewer text %q", base.Text)
	}
	roundTrip, e := base.encode(base.Text)
	if e != nil || roundTrip != raw {
		t.Fatalf("round trip %q: %v", roundTrip, e)
	}
	added, e := base.encode(base.Text + "\nfive")
	if e != nil || added != raw+"\r\nfive" {
		t.Fatal("added newline style changed", e)
	}
}
