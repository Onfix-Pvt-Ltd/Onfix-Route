package codingtools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The subprocess is this test executable. No shell or model service is used.
func TestConsoleFixture(t *testing.T) {
	if os.Getenv("LLMR_NATIVE_FIXTURE") != "yes" {
		return
	}
	var mode uint32
	h := windows.Handle(os.Stdin.Fd())
	if e := windows.GetConsoleMode(h, &mode); e != nil {
		fmt.Println("get console", e)
		os.Exit(2)
	}
	if e := windows.SetConsoleMode(h, mode&^(windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT)); e != nil {
		fmt.Println("set console", e)
		os.Exit(2)
	}
	fmt.Print("NATIVE-READY\r\n")
	var buf [50]byte
	n, err := os.Stdin.Read(buf[:])
	if err != nil || n == 0 {
		os.Exit(3)
	}
	var info windows.ConsoleScreenBufferInfo
	if windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info) != nil {
		os.Exit(4)
	}
	fmt.Printf("GOT-%s-SIZE-%dx%d\r\n", buf[:n], info.Size.X, info.Size.Y)
	os.Exit(0)
}

func TestEmbeddedConsole(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, stop := range []bool{false, true} {
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		defer cancel()
		input := make(chan NativeInput, 4)
		seen := make(chan struct{})
		ready := make(chan struct{})
		var out bytes.Buffer
		stream := NativeIO{Cols: 100, Rows: 25, Input: input, Ready: func() { close(ready) }, Output: func(b []byte) {
			out.Write(b)
			if strings.Contains(out.String(), "NATIVE-READY") {
				select {
				case <-seen:
				default:
					close(seen)
				}
			}
		}}
		end := make(chan error, 1)
		temp := t.TempDir()
		go func() {
			end <- runEmbedded(ctx, command{path: path}, []string{"-test.run=^TestConsoleFixture$"}, temp, append(os.Environ(), "LLMR_NATIVE_FIXTURE=yes"), stream)
		}()
		select {
		case <-seen:
		case err := <-end:
			t.Fatalf("startup: %v, output %q", err, out.String())
		case <-ctx.Done():
			t.Fatal("no terminal output")
		}
		<-ready
		if stop {
			cancel()
		} else {
			input <- NativeInput{Cols: 87, Rows: 31}
			input <- NativeInput{Data: "x"}
		}
		select {
		case err := <-end:
			if stop && err != context.Canceled {
				t.Fatal(err)
			}
			if !stop && (err != nil || !strings.Contains(out.String(), "GOT-x-SIZE-87x31")) {
				t.Fatalf("%v output %q", err, out.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("terminal shutdown stalled")
		}
	}
}

func TestEmbeddedCommands(t *testing.T) {
	p := pairFixture(t)
	for _, tc := range []struct {
		agent, workflow string
		ok              bool
	}{
		{"claude", "", true}, {"codex", "", true}, {"claude", "review", true}, {"claude", "challenge", true}, {"claude", "delegate", true},
		{"codex", "delegate", false}, {"claude", "install", false}, {"--print", "", false}, {"cmd.exe", "", false},
	} {
		c, args, err := p.nativeCommand(tc.agent, tc.workflow)
		if tc.ok != (err == nil) {
			t.Fatal(tc)
		}
		if !tc.ok {
			continue
		}
		if c.path != tc.agent {
			t.Fatal("wrong program")
		}
		if tc.agent == "claude" {
			base := []string{"--setting-sources", "user", "--permission-mode", "default"}
			if tc.workflow != "" {
				base = append(base, "--append-system-prompt", pairInstruction(tc.workflow))
			}
			if !reflect.DeepEqual(args, base) {
				t.Fatal("unexpected Claude flags")
			}
		} else if !strings.Contains(strings.Join(args, " "), `forced_login_method="chatgpt"`) {
			t.Fatal("ChatGPT login not required")
		}
	}
}
