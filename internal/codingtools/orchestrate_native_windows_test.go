package codingtools

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentSpawnedFixture(t *testing.T) {
	if os.Getenv("LLMR_NATIVE_SPAWN_FIXTURE") != "yes" {
		return
	}
	if _, err := os.Stat("spawned.marker"); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestAgentSpawnedBeforeResume(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	spawned, ready := false, false
	stream := NativeIO{Cols: 100, Rows: 25, Output: func([]byte) {},
		Spawned: func(pid uint32) {
			if pid == 0 || spawned || ready {
				t.Error("invalid suspended process notification")
			}
			// The child requires the marker immediately on startup.
			time.Sleep(100 * time.Millisecond)
			if err := os.WriteFile(filepath.Join(dir, "spawned.marker"), nil, 0600); err != nil {
				t.Error(err)
			}
			spawned = true
		},
		Ready: func() {
			if !spawned {
				t.Error("ready before suspended process notification")
			}
			ready = true
		},
	}
	env := append(os.Environ(), "LLMR_NATIVE_SPAWN_FIXTURE=yes")
	err = runEmbedded(ctx, command{path: path}, []string{"-test.run=^TestAgentSpawnedFixture$"}, dir, env, stream)
	if err != nil || !spawned || !ready {
		t.Fatalf("native process startup failed: %v", err)
	}
}
