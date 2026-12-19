package projects

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestEditorJunction(t *testing.T) {
	s, p := editorFixture(t)
	// Fixed command and names under a fresh test directory.
	fixture := filepath.Join(p.Path, "target")
	if err := os.Mkdir(fixture, 0700); err != nil {
		t.Fatal(err)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(system, "cmd.exe"), "/d", "/c", "mklink", "/j", "junction", "target")
	cmd.Dir = p.Path
	if err := cmd.Run(); err != nil {
		t.Skip("junction fixture unavailable", err)
	}
	if _, err := s.Browse(p.ID, "junction"); err == nil {
		t.Fatal("listed junction")
	}
	if _, err := s.SaveFile(p.ID, "junction/test.txt", "", "text"); err == nil {
		t.Fatal("saved through junction")
	}
}
