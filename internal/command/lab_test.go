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

	"llmr.local/pkg/lab"
)

const labSourcesResponse = `{"sources":[{"id":"sample","suite":"sample","tasks":300,"models":[{"id":"sample_ref","label":"Reference"},{"id":"small","label":"Compact"}],"families":["invoice","code"],"first_ms":2000,"total_ms":15000,"illustrative":true,"blocked":""},{"id":"qualified","suite":"holdout","tasks":1000,"blocked":"Holdout evidence is reserved."}]}`

const labReplayResponse = `{"source":{"id":"run1","suite":"study","tasks":30},"scenario":{"id":"run1","family":"invoice","first_ms":3000,"total_ms":18000,"volume":500,"router_usd":0.001,"router_ms":25,"check_usd":0.002,"check_ms":100,"extra_usd":0.01,"omit":["a","b"]},"tasks":30,"groups":10,"folds":5,"advice":"Gather more independent groups.","evaluation_usd":3,"possible_successes":29,"avoidable_usd":0.45,"policies":[{"key":"reference","label":"Reference","tasks":30,"correct":28,"on_time":29,"successful":27,"total_usd":2.4,"per_success_usd":0.0889,"savings":0,"p95_first_ms":123,"p95_total_ms":1000,"attempts":30},{"key":"learned","label":"Learned","tasks":30,"correct":28,"on_time":29,"successful":27,"per_success_usd":null,"savings":0.10,"low":-0.03,"high":0.25,"abstentions":3,"attempts":30,"checks":0,"false_accepts":0,"changed":10,"rows":[{"task":"study-0001","family":"invoice","fold":2,"model":"sample_ref","reason":"Reference fallback","success":true}]}],"calibration":{"predictions":30,"brier":0.1,"confident_errors":2,"bins":[{"lower":0.9,"upper":1,"count":3,"predicted":0.95,"observed":0.9}]}}`

func TestLabSourcesThroughRun(t *testing.T) {
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/admin/lab" || r.Header.Get("Authorization") != "Bearer local-test" {
			t.Error("expected authenticated local read of lab sources")
		}
		_, _ = w.Write([]byte(labSourcesResponse))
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
	args := []string{"lab", "-dir", dir, "sources"}
	if err := Run(context.Background(), args, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, expected := range []string{"Simulated", "Reference (sample_ref)", "Holdout evidence is reserved.", "zero provider calls"} {
		if !strings.Contains(text, expected) {
			t.Errorf("source output missing %q", expected)
		}
	}
	out.Reset()
	if err := Run(context.Background(), append(args, "-json"), &out); err != nil {
		t.Fatal(err)
	}
	var result struct{ Sources []lab.Source }
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || len(result.Sources) != 2 || !result.Sources[0].Illustrative || result.Sources[1].Blocked == "" {
		t.Fatal("missing replay source details")
	}
}

func TestLabReplayScenarioAndOutput(t *testing.T) {
	expected := lab.Scenario{
		ID: "run1", Family: "invoice", FirstMS: 3000, TotalMS: 18000, Volume: 500,
		RouterUSD: .001, RouterMS: 25, CheckUSD: .002, CheckMS: 100, ExtraUSD: .01, Omit: []string{"a", "b"},
	}
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req lab.Scenario
		if r.Method != "POST" || r.URL.Path != "/admin/lab/replay" || json.NewDecoder(r.Body).Decode(&req) != nil || !reflect.DeepEqual(req, expected) {
			t.Errorf("unexpected scenario %+v", req)
		}
		_, _ = w.Write([]byte(labReplayResponse))
	})
	var out bytes.Buffer
	args := []string{"replay", "-id", "run1", "-family", "invoice", "-first-ms", "3000", "-total-ms", "18000", "-volume", "500",
		"-router-usd", ".001", "-router-ms", "25", "-check-usd", ".002", "-check-ms", "100", "-extra-usd", ".01", "-omit", "a, b"}
	if err := c.lab(args, &out); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"10 held-out groups", "500 future tasks", "Reference", "Learned", "-3.0% to +25.0%", "unknown", "FALSE ACCEPTS", "Gather more independent groups.", "Exploratory offline replay"} {
		if !strings.Contains(out.String(), value) {
			t.Errorf("replay output missing %q", value)
		}
	}
	out.Reset()
	if err := c.lab(append(args, "-json"), &out); err != nil {
		t.Fatal(err)
	}
	var report lab.Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.Groups != 10 || len(report.Policies) != 2 ||
		len(report.Policies[1].Rows) != 1 || report.Policies[1].PerSuccessUSD != nil || report.Calibration.Predictions != 30 {
		t.Fatal("JSON report missing replay details")
	}
}

func TestLabReplayDefaultsAndValidation(t *testing.T) {
	var calls atomic.Int64
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req lab.Scenario
		if r.URL.Path != "/admin/lab/replay" || json.NewDecoder(r.Body).Decode(&req) != nil || req.ID != "sample" ||
			req.FirstMS != 0 || req.TotalMS != 0 || req.Family != "" || req.Volume != 0 || len(req.Omit) != 0 {
			t.Errorf("unexpected default scenario %+v", req)
		}
		_, _ = w.Write([]byte(`{"source":{"id":"sample","illustrative":true},"scenario":{"id":"sample","first_ms":2000,"total_ms":15000}}`))
	})
	var out bytes.Buffer
	for _, flags := range [][]string{
		{"-volume", "-1"}, {"-router-usd", "NaN"}, {"-check-ms", "+Inf"}, {"-extra-usd", "-1"},
		{"-first-ms", "120001"}, {"-first-ms", "2000", "-total-ms", "1000"}, {"-omit", "a,,b"}, {"extra"},
	} {
		if err := c.lab(append([]string{"replay"}, flags...), &out); err == nil || calls.Load() != 0 {
			t.Fatalf("invalid flags reached gateway: %v", flags)
		}
	}
	if err := c.lab([]string{"replay"}, &out); err != nil || calls.Load() != 1 || !strings.Contains(out.String(), "Simulated example.") {
		t.Fatal("default simulated replay failed", err)
	}
}

func TestLabHelpWithoutGateway(t *testing.T) {
	var out bytes.Buffer
	if err := Run(context.Background(), []string{"lab", "replay", "-h"}, &out); err != nil ||
		!strings.Contains(out.String(), "-omit") || !strings.Contains(out.String(), "zero") {
		t.Fatal("lab help requires no running gateway", err)
	}
}
