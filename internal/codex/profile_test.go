package codex

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func isolated(t *testing.T) (string, string) {
	t.Helper()
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	binary := "codex"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if err := os.WriteFile(filepath.Join(home, binary), nil, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home)
	return home, dir
}

func TestNamedOverlayAndRollback(t *testing.T) {
	home, dir := isolated(t)
	original := []byte("model = 'existing'\r\n# custom preferences\r\n")
	main := filepath.Join(home, "config.toml")
	if err := os.WriteFile(main, original, 0600); err != nil {
		t.Fatal(err)
	}
	p := New(dir, "http://127.0.0.1:50200")
	if s := p.Status(true); s.Connected || s.Conflict || !s.Installed {
		t.Fatal("initial state", s)
	}
	if err := p.Install(); err != nil {
		t.Fatal(err)
	}
	if err := p.Install(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`model = "auto"`, `base_url = "http://127.0.0.1:50200/v1"`, `env_key = "LLMR_CODEX_KEY"`, "request_max_retries = 0", "stream_max_retries = 0", "supports_websockets = false"} {
		if !strings.Contains(string(data), field) {
			t.Fatal("missing", field)
		}
	}
	if b, err := os.ReadFile(main); err != nil || !bytes.Equal(b, original) {
		t.Fatal("base configuration was changed")
	}
	moved := New(dir, "http://127.0.0.1:50201")
	if s := moved.Status(true); s.Current || !s.Connected || moved.Install() == nil {
		t.Fatal("stale address was accepted")
	}
	if err = moved.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(Path()); !os.IsNotExist(err) {
		t.Fatal("overlay survived disconnect")
	}
	if b, err := os.ReadFile(main); err != nil || !bytes.Equal(b, original) {
		t.Fatal("base configuration was changed on disconnect")
	}
}

func TestNeverReplaceOrRemoveUserFiles(t *testing.T) {
	home, dir := isolated(t)
	p := New(dir, "http://127.0.0.1:50200")
	check := func(p *Profile, original []byte) {
		t.Helper()
		if !p.Status(true).Conflict || p.Install() == nil || p.Remove() == nil {
			t.Fatal("accepted an unowned or changed profile")
		}
		if b, e := os.ReadFile(p.path); e != nil || !bytes.Equal(b, original) {
			t.Fatal("unowned file was changed")
		}
	}
	if err := os.WriteFile(p.path, p.contents, 0600); err != nil {
		t.Fatal(err)
	}
	check(p, p.contents)
	if err := os.Remove(p.path); err != nil {
		t.Fatal(err)
	}
	if err := p.Install(); err != nil {
		t.Fatal(err)
	}
	edited := append(bytes.Clone(p.contents), []byte("# edited by user\n")...)
	if err := os.WriteFile(p.path, edited, 0600); err != nil {
		t.Fatal(err)
	}
	check(p, edited)
	t.Setenv("CODEX_HOME", t.TempDir())
	copyProfile := New(dir, "http://127.0.0.1:50200")
	if err := os.WriteFile(copyProfile.path, p.contents, 0600); err != nil {
		t.Fatal(err)
	}
	check(copyProfile, p.contents)
	t.Setenv("CODEX_HOME", home)
	if err := os.Remove(p.path); err != nil {
		t.Fatal(err)
	}
	// Recover when the profile was manually removed and the gateway moved.
	if err := New(dir, "http://127.0.0.1:50202").Install(); err != nil {
		t.Fatal(err)
	}
}
