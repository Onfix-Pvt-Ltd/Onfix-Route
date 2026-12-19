package projects

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBundledSignIn(t *testing.T) {
	programs := filepath.Join(t.TempDir(), "Program Files")
	git := filepath.Join(programs, "Git", "cmd", "git.exe")
	helper := filepath.Join(programs, "Git", "mingw64", "bin", "git-credential-manager.exe")
	for _, exe := range []string{git, helper} {
		if e := os.MkdirAll(filepath.Dir(exe), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(exe, nil, 0700); e != nil {
			t.Fatal(e)
		}
	}
	t.Setenv("GCM_TRACE", "1")
	t.Setenv("GCM_CREDENTIAL_STORE", "plaintext")
	t.Setenv("PATH", "untrusted")
	g := bundledGit(programs, filepath.Join(programs, "system"))
	if g.git != git || g.helper != helper || strings.Contains(g.searchPath, "untrusted") {
		t.Fatal(g)
	}
	cmd := cloneCommand(t.Context(), g, t.TempDir(), "https://github.com/example/sample.git", "dest")
	if !slices.Contains(cmd.Args, "credential.https://github.com.helper=!exec '"+filepath.ToSlash(helper)+"'") || !slices.Contains(cmd.Args, "http.sslBackend=schannel") || !slices.Contains(cmd.Env, "GCM_GITHUB_AUTHMODES=browser") || !slices.Contains(cmd.Env, "GCM_CREDENTIAL_STORE=wincredman") || slices.Contains(cmd.Env, "GCM_TRACE=1") || slices.Contains(cmd.Env, "GCM_CREDENTIAL_STORE=plaintext") {
		t.Fatal("unexpected authenticated clone configuration")
	}
	if e := os.Remove(helper); e != nil {
		t.Fatal(e)
	}
	if bundledGit(programs, programs).helper != "" {
		t.Fatal("missing bundled credential helper accepted")
	}
}
