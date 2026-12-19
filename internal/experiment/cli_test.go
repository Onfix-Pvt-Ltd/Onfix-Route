package experiment

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfflinePreview(t *testing.T) {
	var out bytes.Buffer
	if err := Run(t.Context(), []string{"bench", "-config", "../../examples/models.json", "-samples", "20", "-rate", "500"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var r Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Mode != "offline_controls" || !r.Complete || r.Live != nil || r.Controls.Passed != 30 || r.Preview == nil || r.Preview.Ceiling != 445568 || len(r.Transport.Paths) != 1 {
		t.Fatalf("invalid preview %+v", r.Preview)
	}
}
func TestRefusesOverwriteAndImplicitLive(t *testing.T) {
	p := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(p, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"bench", "-live"}, {"bench", "-out", p}, {"bench", "unexpected"}} {
		if Run(t.Context(), args, nil, &bytes.Buffer{}) == nil {
			t.Error("accepted", args)
		}
	}
	b, err := os.ReadFile(p)
	if err != nil || strings.TrimSpace(string(b)) != "keep" {
		t.Fatal("overwrote prior report")
	}
}
