package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProjectsBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "SmartServe")
	for _, folder := range []string{"src", "tests", "docs", ".git"} {
		if err := os.MkdirAll(filepath.Join(root, folder), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{".git/HEAD": "ref: refs/heads/main\n", "README.md": "unshared project contents", "package.json": "{}", "tsconfig.json": "{}", ".env": "hidden"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "node", "projects.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"), "LLMR_TEST_FOLDER="+parent)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	} else {
		t.Log(string(out))
	}
	if b, err := os.ReadFile(filepath.Join(root, "README.md")); err != nil || string(b) != "unshared project contents" {
		t.Fatal("forget altered disk")
	}
}
