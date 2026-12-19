package command

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"llmr.local/pkg/route"
)

func conformanceModel(protocol string) route.Model {
	in, out := 1.0, 2.0
	return route.Model{
		ID: "adapter", Model: "test-model", Protocol: protocol, Kind: "custom",
		BaseURL: "http://127.0.0.1:8000/v1/private-path", Local: true,
		Revision: "rev_test", InputRate: &in, OutputRate: &out,
		OutputLimit: 16, KeyEnv: "LLMR_PROVIDER_TEST",
	}
}

func readConformanceReport(t *testing.T, out *bytes.Buffer) conformanceReport {
	t.Helper()
	var report conformanceReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.SchemaVersion != 1 {
		t.Fatal("missing schema version")
	}
	for _, private := range []string{"private-path", "LLMR_PROVIDER_TEST", "sensitive-output"} {
		if strings.Contains(out.String(), private) {
			t.Errorf("conformance output leaked %q", private)
		}
	}
	return report
}

func TestConformancePreview(t *testing.T) {
	for _, tt := range []struct {
		protocol string
		phases   int
		ceiling  float64
	}{
		{"chat", 1, 0.016416},
		{"responses", 2, 0.032832},
		{"messages", 3, 0.032832},
	} {
		t.Run(tt.protocol, func(t *testing.T) {
			model := conformanceModel(tt.protocol)
			calls := 0
			c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "GET" || r.URL.Path != "/admin/state" {
					t.Error("preview must only read gateway state")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"local_only": true, "models": []route.Model{model}})
			})
			var out bytes.Buffer
			if err := c.conformance([]string{"preview", "-id", model.ID, "-json"}, &out); err != nil {
				t.Fatal(err)
			}
			report := readConformanceReport(t, &out)
			if calls != 1 || report.Status != "preview" || len(report.Phases) != tt.phases ||
				report.CeilingUSD == nil || *report.CeilingUSD != tt.ceiling || report.CapUSD != nil ||
				report.Revision != model.Revision || report.Protocol != tt.protocol {
				t.Fatalf("unexpected preview %+v", report)
			}
			if report.Phases[len(report.Phases)-1].MaxOutput != 16 {
				t.Fatal("ignored configured output limit")
			}
		})
	}
}

func TestConformanceRunRequiresCapAndReview(t *testing.T) {
	model := conformanceModel("responses")
	calls, probes := 0, 0
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch r.URL.Path {
		case "/admin/state":
			_ = json.NewEncoder(w).Encode(map[string]any{"local_only": true, "models": []route.Model{model}})
		case "/admin/verify":
			probes++
			var req map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req) != 3 ||
				req["id"] != model.ID || req["revision"] != model.Revision || req["cap_usd"] != 0.05 {
				t.Error("run didn't send the exact selected model revision and cap")
			}
			_, _ = w.Write([]byte(`{"ok":true,"text":"sensitive-output"}`))
		default:
			t.Error("unexpected gateway path")
		}
	})
	var out bytes.Buffer
	args := []string{"run", "-id", model.ID, "-json"}
	for _, extra := range [][]string{nil, {"-cap-usd", "-1"}, {"-cap-usd", "NaN"}, {"-cap-usd", "+Inf"}} {
		if err := c.conformance(append(args, extra...), &out); err == nil || calls != 0 {
			t.Fatal("invalid cap reached the gateway")
		}
		if got := readConformanceReport(t, &out); got.Status != "blocked" {
			t.Fatalf("invalid cap status %s", got.Status)
		}
		out.Reset()
	}
	if err := c.conformance(append(args, "-cap-usd", "0.01"), &out); err == nil || probes != 0 {
		t.Fatal("insufficient cap dispatched a probe")
	}
	report := readConformanceReport(t, &out)
	if report.WithinCap == nil || *report.WithinCap || report.Status != "blocked" {
		t.Fatal("insufficient cap wasn't reflected in output")
	}
	out.Reset()
	if err := c.conformance(append(args, "-cap-usd", "0.05"), &out); err != nil || probes != 1 {
		t.Fatal("approved run failed", err)
	}
	if got := readConformanceReport(t, &out); got.Status != "passed" {
		t.Fatal("expected passed status")
	}
}

func TestConformanceBlocksUnpricedAndPolicy(t *testing.T) {
	model := conformanceModel("chat")
	model.InputRate = nil
	calls := 0
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/admin/state" {
			t.Error("blocked model dispatched a probe")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"local_only": true, "models": []route.Model{model}})
	})
	var out bytes.Buffer
	args := []string{"run", "-id", model.ID, "-cap-usd", "1", "-json"}
	if err := c.conformance(args, &out); err == nil || readConformanceReport(t, &out).Status != "blocked" {
		t.Fatal("unpriced model was allowed")
	}
	out.Reset()
	model = conformanceModel("chat")
	model.Local = false
	model.BaseURL = "https://example.test/v1"
	if err := c.conformance(args, &out); err == nil || readConformanceReport(t, &out).Status != "blocked" {
		t.Fatal("remote model violated local-only policy")
	}
	out.Reset()
	model = conformanceModel("chat")
	model.Revision = ""
	if err := c.conformance(args, &out); err == nil || readConformanceReport(t, &out).Status != "blocked" {
		t.Fatal("missing revision bypassed approval")
	}
	if calls != 3 {
		t.Fatal("unexpected request count")
	}
}

func TestConformanceRunFailureIsRedacted(t *testing.T) {
	model := conformanceModel("messages")
	model.Verified = true
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/state" {
			_ = json.NewEncoder(w).Encode(map[string]any{"local_only": true, "models": []route.Model{model}})
			return
		}
		w.WriteHeader(502)
		_, _ = w.Write([]byte(`{"error":{"message":"sensitive-output"}}`))
	})
	var out bytes.Buffer
	err := c.conformance([]string{"run", "-id", model.ID, "-cap-usd", "1", "-json"}, &out)
	if err == nil || strings.Contains(err.Error(), "sensitive-output") {
		t.Fatal("run failure was lost or disclosed raw content")
	}
	report := readConformanceReport(t, &out)
	if report.Status != "failed" || !report.PreviouslyVerified {
		t.Fatal("failed repeat incorrectly reported success")
	}
}
