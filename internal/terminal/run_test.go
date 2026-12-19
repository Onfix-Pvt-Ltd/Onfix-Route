package terminal

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func script(windows, unix string) string {
	if runtime.GOOS == "windows" {
		return windows
	}
	return unix
}

func TestValidate(t *testing.T) {
	for _, invalid := range []string{" \t\n", "a\x00b", "\xff", strings.Repeat("a", maxCommand+1)} {
		if Validate(invalid) == nil {
			t.Fatal("accepted invalid script")
		}
	}
	if err := Validate("echo 'a'\necho 'b'"); err != nil {
		t.Fatal(err)
	}
}

func TestRunInProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "project.txt"), []byte("project-marker"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PROVIDER_API_KEY", "secret-marker")
	t.Setenv("LLMR_PROFILE", "profile-marker")
	command := script(
		"Get-Content -LiteralPath project.txt\nWrite-Output \"雪$env:PROVIDER_API_KEY$env:LLMR_PROFILE\"",
		"cat project.txt; printf '雪%s%s' \"$PROVIDER_API_KEY\" \"$LLMR_PROFILE\"")
	var output strings.Builder
	result := Run(context.Background(), dir, command, func(s string) { output.WriteString(s) })
	if result.State != "completed" || result.ExitCode != 0 || result.Truncated || !strings.Contains(output.String(), "project-marker") || !strings.Contains(output.String(), "雪") || strings.Contains(output.String(), "secret-marker") || strings.Contains(output.String(), "profile-marker") {
		t.Fatalf("result %+v output %q", result, output.String())
	}
}

func TestNativeFailure(t *testing.T) {
	cmd := script("& \"$env:SystemRoot\\System32\\cmd.exe\" /d /c 'exit /b 23'", "/bin/sh -c 'exit 23'")
	result := Run(context.Background(), t.TempDir(), cmd, nil)
	if result.State != "failed" || result.ExitCode != 23 {
		t.Fatalf("%+v", result)
	}
}

func TestScriptQuoting(t *testing.T) {
	// Shell punctuation inside a quoted literal must survive OS argument parsing.
	command := script(
		"Write-Output 'quoted \"a&b\"; $x | (ok) ''yes'''",
		"printf '%s' 'quoted \"a&b\"; $x | (ok) '\\''yes'\\'''")
	var output strings.Builder
	result := Run(context.Background(), t.TempDir(), command, func(s string) { output.WriteString(s) })
	if result.State != "completed" || strings.TrimSpace(output.String()) != `quoted "a&b"; $x | (ok) 'yes'` {
		t.Fatalf("result %+v output %q", result, output.String())
	}
}

func TestScriptError(t *testing.T) {
	var output strings.Builder
	result := Run(context.Background(), t.TempDir(), script("throw 'synthetic-error'", "echo synthetic-error >&2; exit 1"), func(s string) { output.WriteString(s) })
	if result.State != "failed" || !strings.Contains(output.String(), "synthetic-error") {
		t.Fatalf("result %+v output %q", result, output.String())
	}
}

func TestTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	result := Run(ctx, t.TempDir(), script("Start-Sleep 30", "sleep 30"), nil)
	if result.State != "timeout" || result.ExitCode != -1 {
		t.Fatalf("%+v", result)
	}
}

func TestChildHelper(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "terminal-child-helper" {
		return
	}
	os.Stdout.WriteString("child-ready\n")
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat("released"); err == nil {
			os.WriteFile("escaped", []byte("child survived"), 0600)
			return
		}
	}
}

func TestLiveCancelStopsChild(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ps := "& '" + strings.ReplaceAll(exe, "'", "''") + "' '-test.run=^TestChildHelper$' '--' 'terminal-child-helper'"
	sh := "'" + strings.ReplaceAll(exe, "'", "'\\''") + "' -test.run=^TestChildHelper$ -- terminal-child-helper; echo done"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var output strings.Builder
	result := Run(ctx, dir, script(ps, sh), func(s string) {
		output.WriteString(s)
		if strings.Contains(output.String(), "child-ready") {
			cancel()
		}
	})
	if result.State != "cancelled" || result.ExitCode != -1 {
		t.Fatalf("result %+v output %q", result, output.String())
	}
	if err := os.WriteFile(filepath.Join(dir, "released"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(dir, "escaped")); !os.IsNotExist(err) {
		t.Fatal("child survived cancellation", err)
	}
}

func TestOutputAcrossReads(t *testing.T) {
	src := iotest.OneByteReader(strings.NewReader("hi\x1b[31m雪\x1b]0;secret\x1b\\\n\x00\xff"))
	var output strings.Builder
	if streamOutput(src, func(s string) { output.WriteString(s) }) || output.String() != "hi雪\n�" {
		t.Fatalf("unexpected output %q", output.String())
	}
	output.Reset()
	src = strings.NewReader(strings.Repeat("x", maxOutput-1) + "雪end")
	if !streamOutput(src, func(s string) { output.WriteString(s) }) || output.Len() != maxOutput-1 {
		t.Fatalf("bad byte limit %d", output.Len())
	}
}
