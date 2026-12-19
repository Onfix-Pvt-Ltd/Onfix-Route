package projects

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestRegistry(t *testing.T) {
	profile, parent := t.TempDir(), t.TempDir()
	s := New(profile)
	p, e := s.Create(parent, "Sample project")
	if e != nil {
		t.Fatal(e)
	}
	if p.ID == "" || p.Path != filepath.Join(parent, p.Name) || !p.Available {
		t.Fatal(p)
	}
	if _, e = s.Create(parent, p.Name); e == nil {
		t.Fatal("accepted existing folder")
	}
	other, e := s.Create(parent, "other")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(p.Path, ".git"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(p.Path, ".git", "HEAD"), []byte("ref: refs/heads/test/topic\n"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"main.go", ".env", "id_ed25519", "private.key", "credentials.txt"} {
		if e = os.WriteFile(filepath.Join(p.Path, name), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = os.Mkdir(filepath.Join(p.Path, "src"), 0700); e != nil {
		t.Fatal(e)
	}
	// Creating symlinks can require elevation on Windows.
	_ = os.Symlink(other.Path, filepath.Join(p.Path, "outside"))
	p2, e := New(profile).Open(p.Path)
	if e != nil || p2.ID != p.ID || p2.Branch != "test/topic" {
		t.Fatal(p2, e)
	}
	list, e := s.List()
	if e != nil || len(list) != 2 || list[0].ID != p.ID {
		t.Fatal(list, e)
	}
	entries, e := s.Entries(p.ID)
	if e != nil || !slices.Equal(entries, []Entry{{"src", true}, {"main.go", false}}) {
		t.Fatal(entries, e)
	}
	if e = os.Rename(p.Path, p.Path+".old"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Get(p.ID); !errors.Is(e, errChanged) {
		t.Fatal(e)
	}
	if e = os.Mkdir(p.Path, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Entries(p.ID); !errors.Is(e, errChanged) {
		t.Fatal(e)
	}
	list, e = s.List()
	if e != nil || list[0].Available {
		t.Fatal(list, e)
	}
	fresh, e := s.Open(p.Path)
	if e != nil || fresh.ID == p.ID {
		t.Fatal(fresh, e)
	}
	if e = s.Forget(fresh.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(fresh.Path); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Get(fresh.ID); !errors.Is(e, errMissing) {
		t.Fatal(e)
	}
}

func TestValidation(t *testing.T) {
	if repo, name, err := repository("https://github.com/example/sample/"); err != nil || name != "sample" || repo != "https://github.com/example/sample.git" {
		t.Fatal("expected a GitHub repository link copied from the browser")
	}
	s := New(t.TempDir())
	parent := t.TempDir()
	for _, name := range []string{"", "..", "a/b", "a\\b", "trailing.", "bad:ads", "trailing ", "line\nbreak"} {
		if _, e := s.Create(parent, name); e == nil {
			t.Errorf("accepted %q", name)
		}
	}
	for _, path := range []string{"relative", "//server/share", "\\\\server\\share", "\\\\?\\C:\\device"} {
		if _, e := s.Open(path); e == nil {
			t.Errorf("accepted %q", path)
		}
	}
	for _, url := range []string{"git@github.com:a/b", "https://other.invalid/a/b", "https://x@github.com/a/b", "https://github.com/me/../x", "https://github.com/a/b?q=1", "https://github.com/a/b#ref", "https://github.com/a/%2e", "--upload-pack=x", "https://github.com/a/.git", "https://github.com:443/a/b"} {
		if _, _, e := repository(url); e == nil {
			t.Errorf("accepted %q", url)
		}
	}
}

func TestListingBound(t *testing.T) {
	s := New(t.TempDir())
	folder := t.TempDir()
	for i := range 120 {
		if e := os.WriteFile(filepath.Join(folder, fmt.Sprintf("file%03d", i)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	p, e := s.Open(folder)
	if e != nil {
		t.Fatal(e)
	}
	items, e := s.Entries(p.ID)
	if e != nil || len(items) != 100 {
		t.Fatalf("listed %d entries: %v", len(items), e)
	}
}

func TestConcurrentOpen(t *testing.T) {
	profile, parent := t.TempDir(), t.TempDir()
	var wg sync.WaitGroup
	for i := range 10 {
		path := filepath.Join(parent, fmt.Sprint(i))
		if e := os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := New(profile).Open(path); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	all, e := New(profile).List()
	if e != nil || len(all) != 10 {
		t.Fatal(all, e)
	}
}

// When the test binary is copied as git, act as an offline clone fixture.
func TestMain(m *testing.M) {
	if strings.EqualFold(strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), "git") {
		args := os.Args[1:]
		for _, arg := range args {
			if strings.Contains(arg, "credential.https://github.com.helper") {
				os.Exit(5)
			}
		}
		if os.Getenv("GCM_INTERACTIVE") != "" {
			os.Exit(6)
		}
		if len(args) < 4 || !slices.Contains(args, "--template=") || !slices.Contains(args, "--no-recurse-submodules") || args[len(args)-3] != "--" || os.Getenv("GIT_CONFIG_NOSYSTEM") != "1" || os.Getenv("GIT_ALLOW_PROTOCOL") != "https" || os.Getenv("GIT_CONFIG_COUNT") != "" || os.Getenv("HTTPS_PROXY") != "" {
			os.Exit(2)
		}
		if args[len(args)-2] != "https://github.com/example/sample.git" {
			if args[len(args)-2] == "https://github.com/example/partial.git" {
				_ = os.WriteFile(filepath.Join(args[len(args)-1], "keep"), []byte("new data"), 0600)
			}
			fmt.Fprint(os.Stderr, "sensitive fixture stderr")
			os.Exit(3)
		}
		path := args[len(args)-1]
		if os.Mkdir(filepath.Join(path, ".git"), 0700) != nil || os.WriteFile(filepath.Join(path, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0600) != nil {
			os.Exit(4)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCloneOffline(t *testing.T) {
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	bin := t.TempDir()
	name := "git"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	src, e := os.Open(exe)
	if e != nil {
		t.Fatal(e)
	}
	defer src.Close()
	dst, e := os.OpenFile(filepath.Join(bin, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if e != nil {
		t.Fatal(e)
	}
	_, e = io.Copy(dst, src)
	if e = errors.Join(e, dst.Close()); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GCM_INTERACTIVE", "true")
	t.Setenv("HTTPS_PROXY", "sensitive")
	s, parent := New(t.TempDir()), t.TempDir()
	p, e := s.Clone(t.Context(), parent, "https://github.com/example/sample")
	if e != nil || p.Repo != "https://github.com/example/sample.git" || p.Branch != "main" || p.Name != "sample" {
		t.Fatal(p, e)
	}
	again, e := s.Open(p.Path)
	if e != nil || p != again {
		t.Fatal(again, e)
	}
	if _, e = s.Clone(t.Context(), parent, p.Repo); e == nil {
		t.Fatal("cloned over existing folder")
	}
	if _, e = s.Clone(t.Context(), parent, "https://github.com/example/fail"); e == nil || strings.Contains(e.Error(), "sensitive") {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(parent, "fail")); !os.IsNotExist(e) {
		t.Fatal("empty clone reservation left behind")
	}
	if _, e = s.Clone(t.Context(), parent, "https://github.com/example/partial"); e == nil {
		t.Fatal("partial clone accepted")
	}
	if data, e := os.ReadFile(filepath.Join(parent, "partial", "keep")); e != nil || string(data) != "new data" {
		t.Fatal("partial clone data removed")
	}
	list, e := s.List()
	if e != nil || len(list) != 1 {
		t.Fatal(list, e)
	}
}
