package gateway

import (
	"context"
	"encoding/json"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"llmr.local/internal/codingtools"
)

type testChangeList struct {
	Version, Scope   string
	Files            []fileChange
	Running, Partial bool
	HasTask          bool `json:"has_task"`
}

func changeList(s *studioFixture, input object) testChangeList {
	s.t.Helper()
	var list testChangeList
	raw := s.post("changes", input, 200)
	if err := json.Unmarshal([]byte(raw), &list); err != nil || list.Version == "" || list.Files == nil {
		s.t.Fatal("invalid comparison", err)
	}
	return list
}

func TestChangesScopeAndApproval(t *testing.T) {
	s := setupStudio(t)
	dir := s.project.Path
	write := func(path, text string) {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("app.js", "old\n")
	write("remove.js", "removed line\n")
	write("binary.dat", "earlier text\n")
	write("unchanged.js", "unchanged\n")
	list := changeList(s, object{})
	if list.Scope != "editor" || len(list.Files) != 0 || list.HasTask {
		t.Fatal(list)
	}
	write("app.js", "user edit before approval\n")
	k := s.review("loop-preview", object{"mode": "team", "lead": "claude", "rounds": 2, "task": "change saved files"})
	s.post("changes", object{"scope": "task"}, 409)
	s.projects.loop = func(ctx context.Context, folder string, _ codingtools.LoopPlan, valid func() bool, _ func(codingtools.LoopEvent)) codingtools.LoopResult {
		if folder != dir || !valid() {
			t.Error("unexpected fixture context")
		}
		if err := os.WriteFile(filepath.Join(folder, "app.js"), []byte("new\n"), 0600); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "add.js"), []byte("line\n"), 0600); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "binary.dat"), []byte("\x00"), 0600); err != nil {
			t.Error(err)
		}
		if err := os.Remove(filepath.Join(folder, "remove.js")); err != nil {
			t.Error(err)
		}
		return codingtools.LoopResult{State: "complete", Round: 1, Message: "fixture complete"}
	}
	s.post("loop-start", object{"token": k}, 200)
	write("app.js", "later edit\n")
	list = changeList(s, object{})
	if list.Scope != "task" || !list.HasTask || list.Running || !list.Partial || len(list.Files) != 3 {
		t.Fatal(list)
	}
	for i, kind := range []string{"added", "modified", "deleted"} {
		f := list.Files[i]
		if f.Kind != kind || (f.Revision == "") != (kind == "deleted") || f.Added != []int{1, 1, 0}[i] || f.Removed != []int{0, 1, 1}[i] {
			t.Fatal(f)
		}
	}
	req := object{"version": list.Version, "path": "app.js"}
	diff := s.post("change-diff", req, 200)
	if !strings.Contains(diff, "user edit before approval") || !strings.Contains(diff, "new") || strings.Contains(diff, "later edit") {
		t.Fatal("task snapshot boundaries", diff)
	}
	for _, path := range []string{"unchanged.js", "binary.dat", "../app.js", ".env"} {
		s.post("change-diff", object{"version": list.Version, "path": path}, 409)
	}
	s.post("apply", object{"token": list.Version}, 409)
	old := s.c.Jar
	s.c.Jar, _ = cookiejar.New(nil)
	s.send("/admin/login", "", object{"token": s.admin}, 200)
	s.post("change-diff", req, 409)
	s.post("changes", object{"scope": "task"}, 409)
	s.c.Jar = old
	editor := changeList(s, object{"scope": "editor"})
	s.post("change-diff", req, 409)
	diff = s.post("change-diff", object{"path": "app.js", "version": editor.Version}, 200)
	if !strings.Contains(diff, "old") || !strings.Contains(diff, "later edit") {
		t.Fatal("editor snapshot boundaries", diff)
	}
	if len(s.state().Receipts) > 0 {
		t.Fatal("comparison used inference")
	}
}

func TestChangesFolderAndRevocation(t *testing.T) {
	s := setupStudio(t)
	ref, err := s.projects.folders.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{ref.Path: "old\n", s.project.Path: "new\n"} {
		if err = os.WriteFile(filepath.Join(path, "file.txt"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []object{{"scope": "folder"}, {"scope": "folder", "reference": s.project.ID}, {"scope": "editor", "reference": ref.ID}, {"scope": "other"}, {"path": ref.Path}} {
		s.post("changes", bad, 400)
	}
	s.post("changes", object{"scope": "folder", "reference": ref.Path}, 409)
	list := changeList(s, object{"scope": "folder", "reference": ref.ID})
	if len(list.Files) != 1 || list.Files[0].Kind != "modified" {
		t.Fatal(list)
	}
	req := object{"path": "file.txt", "version": list.Version}
	s.post("change-diff", req, 200)
	s.send("/admin/projects/forget", "", object{"id": ref.ID}, 200, "Origin", s.base)
	s.post("change-diff", req, 409)
	s.post("changes", object{"scope": "folder", "reference": ref.ID}, 409)
	s.send("/admin/logout", "", object{}, 200)
	if len(s.studio.changes.slots) != 0 {
		t.Fatal("comparison retained after logout")
	}
}
