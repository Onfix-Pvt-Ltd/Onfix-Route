package command

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/internal/gateway"
)

func comparisonClient(t *testing.T, handler http.HandlerFunc) client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return client{control: control{Port: port, Token: "local-test"}, http: server.Client(), ctx: context.Background()}
}

func TestComparisonPreviewRequiresCapAndRedactsPrompts(t *testing.T) {
	var calls atomic.Int64
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/admin/tests/preview" || r.Method != "POST" {
			t.Error("unexpected request")
		}
		var req gateway.TestRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Cap == nil || *req.Cap != 0 ||
			req.Suite != "screen" || len(req.IDs) != 2 || req.IDs[0] != "ref" || req.First != 2000 || req.Total != 15000 || req.Limit != 256 {
			t.Error("preview settings differ")
		}
		_, _ = w.Write([]byte(`{"suite":"screen","token":"preview_test","expires_at":"2026-01-01T00:00:00Z","models":[{"id":"ref","label":"Fixed reference","origin":"https://example.test","model":"a"}],"tasks":[{"id":"screen-0001","family":"invoice","messages":[{"role":"user","content":"private text"}]}],"first_ms":2000,"total_ms":15000,"max_tokens":256,"calls":1,"cap_usd":0,"ceiling_usd":0,"within_cap":true}`))
	})
	var out bytes.Buffer
	if err := c.compare([]string{"preview", "-ids", "ref,small"}, &out); err == nil || calls.Load() != 0 {
		t.Fatal("missing explicit cap should fail before requesting")
	}
	args := []string{"preview", "-ids", "ref,small", "-cap-usd", "0"}
	if err := c.compare(args, &out); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); strings.Contains(text, "private text") || !strings.Contains(text, "preview_test") ||
		!strings.Contains(text, "screen-0001") || !strings.Contains(text, "https://example.test") {
		t.Fatal("unexpected preview output")
	}
	out.Reset()
	if err := c.compare(append(args, "-json"), &out); err != nil || !strings.Contains(out.String(), "private text") {
		t.Fatal("explicit JSON preview should include public task inputs")
	}
}

func TestComparisonPrivateStudyPreview(t *testing.T) {
	file := filepath.Join(t.TempDir(), "private.json")
	if err := os.WriteFile(file, []byte(`[{"group":"vendor","document":"private document one","answer":{}},{"group":"vendor","document":"private document two","answer":{}}]`), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req gateway.TestRequest
		if r.URL.Path != "/admin/tests/preview" || r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil ||
			req.Suite != "study" || req.Independent || len(req.IDs) != 4 || len(req.Cases) != 2 || req.Cases[0].Group != req.Cases[1].Group {
			t.Error("expected private development cases with shared group and three challengers")
		}
		_, _ = w.Write([]byte(`{"suite":"study","token":"preview_test","expires_at":"2026-01-01T00:00:00Z","models":[{"id":"ref","label":"Reference"}],"tasks":[{"id":"study-0001","family":"invoice","messages":[{"role":"user","content":"private document one"}]}],"calls":8,"within_cap":true}`))
	})
	var out bytes.Buffer
	args := []string{"preview", "-suite", "study", "-ids", "ref,a,b,c", "-cap-usd", "0", "-cases", file}
	if err := c.compare(append(args, "-independent"), &out); err == nil || calls.Load() != 0 {
		t.Fatal("study should reject an independence attestation")
	}
	if err := c.compare(args[:len(args)-2], &out); err == nil || calls.Load() != 0 {
		t.Fatal("study should require the private cases file")
	}
	if err := c.compare(args, &out); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); calls.Load() != 1 || !strings.Contains(text, "unavailable for qualification") || strings.Contains(text, "private document one") {
		t.Fatalf("unexpected study preview output %q", text)
	}
}

func TestComparisonHoldoutStillRequiresIndependent(t *testing.T) {
	var calls atomic.Int64
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		t.Error("unattested holdout reached gateway")
	})
	var out bytes.Buffer
	if err := c.compare([]string{"preview", "-suite", "holdout", "-ids", "ref,a", "-cap-usd", "0", "-cases", "private.json"}, &out); err == nil || calls.Load() != 0 {
		t.Fatal("holdout still requires an independence attestation")
	}
}

func TestComparisonFeedbackRequiresExplicitCorrectness(t *testing.T) {
	var calls atomic.Int64
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/admin/tests/feedback" || r.Method != "POST" {
			t.Error("unexpected request")
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req["id"] != "decision-test" || req["correct"] != false {
			t.Error("explicit false should be preserved")
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	var out bytes.Buffer
	args := []string{"feedback", "-id", "decision-test"}
	if err := c.compare(args, &out); err == nil || calls.Load() != 0 {
		t.Fatal("missing explicit correctness should fail before requesting")
	}
	if err := c.compare(append(args, "-correct=false", "-json"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"ok": true`) {
		t.Fatal("missing JSON acknowledgement")
	}
}

func TestComparisonSampleRequiresVersion(t *testing.T) {
	var calls atomic.Int64
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req map[string]string
		if r.URL.Path != "/admin/tests/sample" || r.Method != "POST" || json.NewDecoder(r.Body).Decode(&req) != nil || len(req) != 1 || req["version"] != "reviewed" {
			t.Error("expected the reviewed profile version")
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	var out bytes.Buffer
	if c.compare([]string{"sample"}, &out) == nil || calls.Load() != 0 {
		t.Fatal("missing version dispatched a request")
	}
	if err := c.compare([]string{"sample", "-version", "reviewed"}, &out); err != nil || calls.Load() != 1 || !strings.Contains(out.String(), "reference passed") {
		t.Fatal("sample failed", err)
	}
}

func TestComparisonDemoWaitsForCompletion(t *testing.T) {
	c := comparisonClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/admin/tests/preview":
			_, _ = w.Write([]byte(`{"suite":"demo","token":"sample","within_cap":true}`))
		case "/admin/tests/run":
			_, _ = w.Write([]byte(`{"id":"sample-run","suite":"demo","status":"running","calls":56}`))
		case "/admin/tests":
			_, _ = w.Write([]byte(`{"runs":[{"id":"sample-run","suite":"demo","status":"complete","calls":56,"done":56}]}`))
		default:
			t.Error("unexpected request")
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	c.ctx = ctx
	var out bytes.Buffer
	if err := c.compare([]string{"demo", "-json"}, &out); err != nil {
		t.Fatal(err)
	}
	var run gateway.Run
	if err := json.Unmarshal(out.Bytes(), &run); err != nil || run.ID != "sample-run" || run.Status != "complete" || run.Done != 56 {
		t.Fatal("demo should print exactly the final run JSON")
	}
}
