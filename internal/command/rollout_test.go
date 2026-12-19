package command

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/internal/gateway"
)

const rolloutResponse = `{"simulation":false,"now":"2026-12-18T00:00:00Z","profile":{"version":"pilot_one","mode":"pilot","percent":1,"candidate":"alt","candidate_label":"Compact","reference":"ref","reference_label":"Reference","origin":"http://localhost:8080","expires_at":"2026-12-21T00:00:00Z","reference_cost_per_success_usd":0.01},"gate":{"next":5,"needed":60,"remaining":1,"ready":false,"reason":"Complete the remaining correctness review.","ready_at":"2026-12-19T00:00:00Z","savings":0.6},"in_flight":1,"stages":[{"percent":1,"started_at":"2026-12-17T00:00:00Z","completed":60,"reviewed":59,"spend_usd":0.24,"last_sample_at":"2026-12-18T00:00:00Z"}],"reviews":[{"id":"dec_one","at":"2026-12-18T00:00:00Z","percent":1,"first_ms":100,"total_ms":500,"cost_usd":0.004}],"events":[{"at":"2026-12-17T00:00:00Z","version":"pilot_one","from":"Shadow","to":"1%","reason":"First stage approved."}]}`

func TestRolloutStatusAndDemo(t *testing.T) {
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/admin/rollout" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("expected authenticated rollout read")
		}
		if scenario := r.URL.Query().Get("demo"); scenario != "" {
			if scenario != "waiting" {
				t.Error("unexpected example scenario")
			}
			_, _ = w.Write([]byte(strings.Replace(rolloutResponse, `"simulation":false`, `"simulation":true`, 1)))
			return
		}
		_, _ = w.Write([]byte(rolloutResponse))
	})
	dir := t.TempDir()
	controlJSON, err := json.Marshal(c.control)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control.json"), controlJSON, 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"rollout", "-dir", dir, "status"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"Compact", "59/60", "60.00%", "dec_one", "First stage approved.", "Complete the remaining correctness review.", "24-hour", "llmr rollout feedback", "llmr rollout stop"} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("status missing %q", expected)
		}
	}
	if strings.Contains(out.String(), "llmr rollout advance") {
		t.Fatal("blocked gate suggests advancement")
	}
	out.Reset()
	if err := c.rollout([]string{"demo", "-scenario", "waiting"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Simulated example") || strings.Contains(out.String(), "llmr rollout feedback") || strings.Contains(out.String(), "llmr rollout stop") {
		t.Fatal("example must identify read-only evidence and omit write guidance")
	}
	out.Reset()
	if err := c.rollout([]string{"demo", "-scenario", "waiting", "-json"}, &out); err != nil {
		t.Fatal(err)
	}
	var status gateway.RolloutStatus
	if err := json.Unmarshal(out.Bytes(), &status); err != nil || !status.Simulation || len(status.Reviews) != 1 || status.Gate.Next != 5 {
		t.Fatal("invalid JSON status", err)
	}
}

func TestRolloutMutationsAndValidation(t *testing.T) {
	var calls atomic.Int64
	want := map[string]map[string]any{
		"/admin/rollout/advance": {"version": "pilot_one", "from": float64(5), "to": float64(25)},
		"/admin/rollout/stop":    {"version": "pilot_one"},
		"/admin/tests/feedback":  {"id": "dec_one", "correct": false},
	}
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var got map[string]any
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer local-test" || json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, want[r.URL.Path]) {
			t.Errorf("unexpected mutation %s %+v", r.URL.Path, got)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	var out bytes.Buffer
	for _, args := range [][]string{
		{"demo", "-scenario", "unknown"},
		{"advance", "-version", "pilot_one", "-from", "1", "-to", "25"},
		{"advance", "-from", "5", "-to", "25"},
		{"advance", "-version", "pilot_one", "-from", "100", "-to", "0"},
		{"advance", "-version", "pilot_one", "-from", "1"},
		{"stop"},
		{"feedback", "-id", "dec_one"},
		{"feedback", "-id", "dec_one", "-correct"},
		{"feedback", "-correct=false"},
		{"feedback", "-id", "dec_one", "-correct=maybe"},
		{"status", "extra"},
	} {
		if err := c.rollout(args, &out); err == nil || calls.Load() != 0 {
			t.Fatalf("invalid arguments reached gateway: %v", args)
		}
	}
	for _, args := range [][]string{
		{"advance", "-version", "pilot_one", "-from", "5", "-to", "25"},
		{"stop", "-version", "pilot_one"},
		{"feedback", "-id", "dec_one", "-correct=false"},
	} {
		if err := c.rollout(args, &out); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 3 {
		t.Fatal("expected exactly three writes")
	}
}
