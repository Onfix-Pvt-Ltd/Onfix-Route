package codingtools

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Optional smoke check. Never submit a task or accept a trust prompt. Output
// may contain account details, so only the display classification is logged.
func TestInstalledEmbeddedSessions(t *testing.T) {
	if os.Getenv("LLMR_NATIVE_SMOKE") != "1" {
		t.Skip("set LLMR_NATIVE_SMOKE=1 for installed CLI startup checks")
	}
	for _, name := range []string{"codex", "claude"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			root := t.TempDir()
			var buf bytes.Buffer
			var screen bool
			opened := false
			workflow := ""
			if name == "claude" {
				workflow = "review"
			}
			err := RunNative(ctx, root, name, workflow, func() bool { return true }, NativeIO{
				Cols: 110, Rows: 32, Ready: func() { opened = true },
				Output: func(b []byte) {
					if buf.Len() < 131072 {
						buf.Write(b)
					}
					s := strings.ToLower(buf.String())
					if strings.Contains(s, "trust") || strings.Contains(s, "welcome to") || strings.Contains(s, "for shortcuts") || strings.Contains(s, "to continue") || strings.Contains(s, "permission mode") || strings.Contains(s, "context left") || strings.Contains(s, "to select") {
						screen = true
						cancel()
					}
				},
			})
			if !opened || !screen || err != context.Canceled {
				t.Fatalf("opened %v, recognized interactive screen %v, bytes %d, result %v", opened, screen, buf.Len(), err)
			}
			t.Log("Interactive screen recognized and session cancelled without input.")
		})
	}
}
