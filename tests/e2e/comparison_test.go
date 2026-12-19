package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/eval/fixture"
	"llmr.local/eval/pilot"
	"llmr.local/internal/gateway"
	"llmr.local/pkg/lab"
)

// A disposable regression control for the consent flow. The documents are
// synthetic and correlated. They cannot establish real model performance.
func browserControls() []pilot.Case {
	var cases []pilot.Case
	for i := 1; i <= 460; i++ {
		cases = append(cases, pilot.Case{Group: fmt.Sprintf("test-%d", i),
			Document: fmt.Sprintf("UI fixture document %d. Invoice SH-%d, 2026-05-19. USD 17.25 due.", i, i),
			Answer:   json.RawMessage(fmt.Sprintf(`{"invoice_number":"SH-%d","invoice_date":"2026-05-19","currency":"USD","total_minor":1725}`, i))})
	}
	return cases
}

// Match exact requests to known positive and negative controls. The fixture
// server receives no expected answers, has no provider key and runs on loopback.
func pairedModels(t *testing.T, suite string) ([]string, *atomic.Int32) {
	cases, err := pilot.Tasks(suite, nil)
	if err != nil {
		t.Fatal(err)
	}
	lookup := map[string]fixture.Task{}
	if suite == "screen" {
		controls, err := pilot.Tasks("holdout", browserControls())
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, controls...)
	}
	for _, c := range cases {
		raw, _ := json.Marshal(c.Messages)
		lookup[string(raw)] = c
	}
	count := new(atomic.Int32)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string
			Messages []fixture.Message
			Stream   bool
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || !req.Stream || r.Header.Get("Authorization") != "" || r.URL.Path != "/v1/chat/completions" || (req.Model != "reference" && req.Model != "challenger") {
			t.Error("unexpected provider request")
			w.WriteHeader(400)
			return
		}
		count.Add(1)
		raw, _ := json.Marshal(req.Messages)
		c, ok := lookup[string(raw)]
		answer := c.Example
		if len(req.Messages) == 1 && req.Messages[0].Content == gateway.VerifyMessage {
			answer = "ready"
		} else if !ok {
			t.Error("unrecognized task")
			w.WriteHeader(400)
			return
		}
		if req.Model == "challenger" && c.Family == "challenge" {
			answer = c.Wrong
		}
		content, _ := json.Marshal(answer)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, `data: {"id":"control","object":"chat.completion.chunk","created":123,"model":%q,"choices":[{"index":0,"delta":{"content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":15,"completion_tokens":12,"total_tokens":27}}`+"\n\ndata: [DONE]\n\n", req.Model, content)
	}))
	t.Cleanup(provider.Close)
	ids := []string{}
	for i, name := range []string{"reference", "challenger"} {
		price := []string{"4", "1"}[i]
		saved := cli(t, "add", "-url", provider.URL+"/v1", "-model", name, "-label", []string{"Local control", "Small control"}[i], "-input-rate", price, "-output-rate", price)
		var m struct{ ID string }
		if json.Unmarshal([]byte(saved), &m) != nil || m.ID == "" {
			t.Fatal("missing model ID")
		}
		cli(t, "verify", "-id", m.ID)
		ids = append(ids, m.ID)
	}
	cli(t, "pin", "-id", ids[0])
	return ids, count
}

func TestCompareCLI(t *testing.T) {
	launch(t)
	ids, count := pairedModels(t, "pilot")
	var demo gateway.Run
	if json.Unmarshal([]byte(cli(t, "compare", "demo", "-json")), &demo) != nil || demo.Status != "complete" || demo.Eligible || demo.Done != 56 || len(demo.Scores) != 6 {
		t.Fatal("demo did not produce an illustrative scorecard")
	}
	var q gateway.Quote
	raw := cli(t, "compare", "preview", "-ids", strings.Join(ids, ","), "-cap-usd", "20", "-suite", "pilot", "-json")
	if json.Unmarshal([]byte(raw), &q) != nil || !q.WithinCap || q.Calls != 600 || count.Load() != 2 {
		t.Fatal("bad quote or unexpected dispatch", count.Load())
	}
	var run gateway.Run
	if json.Unmarshal([]byte(cli(t, "compare", "run", "-token", q.Token, "-json")), &run) != nil || run.Eligible || run.Status != "complete" || run.Done != 600 || count.Load() != 602 || run.Cost == nil || *run.Cost > q.Ceiling {
		t.Fatal("unexpected results", run.Status, count.Load())
	}
	var report gateway.Report
	if json.Unmarshal([]byte(cli(t, "compare", "report", "-id", run.ID, "-json")), &report) != nil || len(report.Rows) != 600 {
		t.Fatal("incomplete report")
	}
	for _, row := range report.Rows {
		want := row.ID != ids[1] || row.Family != "challenge"
		if row.Correct != want || row.CostUSD == nil || !row.OnTime {
			t.Fatalf("bad grade %+v", row)
		}
	}
	var replay lab.Report
	if json.Unmarshal([]byte(cli(t, "lab", "replay", "-id", run.ID, "-json")), &replay) != nil || replay.Source.Illustrative || replay.Tasks != 300 || replay.Groups != 53 || len(replay.Policies) != 6 || replay.EvaluationUSD == nil || count.Load() != 602 {
		t.Fatal("pilot replay missing, changed assignment group count or made another call")
	}
	if replay.Policies[5].Checks == 0 || replay.Policies[0].Successful != 300 || replay.Policies[2].Changed == 0 {
		t.Fatal("no independent check coverage, baseline success or measured assignment")
	}
	for _, p := range replay.Policies {
		t.Logf("%s: %d successes, %d changed, %d checks, %d attempts, $%.7f per success", p.Key, p.Successful, p.Changed, p.Checks, p.Attempts, *p.PerSuccessUSD)
	}
	t.Logf("300 matched controls, %d calls, simulated token cost $%.6f, no profile enabled", run.Done, *run.Cost)
	matchPilotCLI(t, run.ID, ids)
	if count.Load() != 602 {
		t.Fatal("paired replay dispatched extra model requests")
	}
}

func TestCompareBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	_, count := pairedModels(t, "screen")
	file := filepath.Join(t.TempDir(), "comparison.json")
	raw, _ := json.Marshal(browserControls())
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LLMR_BROWSER_CASES", file)
	cmd := exec.CommandContext(t.Context(), "node", "compare.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	if count.Load() != 2+56+920+1 {
		t.Fatal("expected verification, screen, holdout and exactly one shadow call", count.Load())
	}
	t.Log(string(out))
}
