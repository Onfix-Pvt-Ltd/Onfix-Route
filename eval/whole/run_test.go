package whole

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"llmr.local/eval"
	"llmr.local/eval/extract"
	"llmr.local/internal/chat"
)

func configured(url string) eval.Config {
	cap := int64(1000000)
	in, out := 1., 3.
	return eval.Config{FirstMS: 2000, TotalMS: 15000, MaxOutput: 512, Cap: &cap, Models: []eval.Model{
		{Name: "First", Model: "script", InputRate: &in, OutputRate: &out, Base: url},
		{Name: "Second", Model: "script", InputRate: &in, OutputRate: &out, Base: url},
	}}
}

func TestWholeLiveUsesFreshSessionsAndPricesAllTurns(t *testing.T) {
	script := NewScript()
	var mu sync.Mutex
	counts := map[string]int{}
	var order []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-LLMR-Session")
		if id == "" {
			t.Error("missing session")
		}
		mu.Lock()
		if counts[id] == 0 {
			order = append(order, r.Header.Get("Authorization"))
		}
		counts[id]++
		mu.Unlock()
		script.ServeHTTP(w, r)
	}))
	defer s.Close()
	c := configured(s.URL + "/v1")
	c.Models[0].KeyEnv = "WHOLE_TEST_ONLY"
	t.Setenv("WHOLE_TEST_ONLY", "testing-secret")
	c.Models[1].Fixed = 10
	p, err := Preview(c)
	if err != nil || !p.WithinCap || p.Ceiling != 934368 || script.calls.Load() != 0 {
		t.Fatal(p, err)
	}
	r, err := Live(t.Context(), c)
	if err != nil || r.Stopped != "" || r.Simulated || len(r.Checks) != 0 || r.Candidate.Successful != 22 || r.Baseline.Successful != 22 || script.calls.Load() != 96 {
		t.Fatal(err, r.Stopped, r.Candidate, r.Baseline)
	}
	if math.Abs(*r.Candidate.TotalUSD-.014208) > 1e-10 || math.Abs(*r.Baseline.TotalUSD-.014688) > 1e-10 {
		t.Fatal("billing missed a turn or failed attempt")
	}
	if _, err := Review(r); err != nil {
		t.Fatal("real report rejected", err)
	}
	raw, _ := json.Marshal(r)
	for _, private := range []string{"testing-secret", "WHOLE_TEST_ONLY", s.URL, "replacement", "tool_call_id", "total >= threshold", "total_minor"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("leaked trace data")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(counts) != 48 || order[0] != "Bearer testing-secret" || order[1] != "" || order[2] != "" || order[3] != order[0] {
		t.Fatal("task isolation or ordering")
	}
	multi := 0
	for _, n := range counts {
		if n == 3 {
			multi++
		} else if n != 1 {
			t.Fatalf("unexpected turn count %d", n)
		}
	}
	if multi != 24 {
		t.Fatal("expected two independent attempts per code task")
	}
}

func TestWholePreflightAndStops(t *testing.T) {
	var calls atomic.Int32
	var code atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if code.Load() != 0 {
			w.WriteHeader(int(code.Load()))
			return
		}
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"NO\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":9000,\"completion_tokens\":5}}\n\ndata: [DONE]\n\n")
	}))
	defer s.Close()
	c := configured(s.URL + "/v1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, err := Live(ctx, c)
	if err != nil || r.Stopped != "canceled" || r.Candidate.Calls != 0 || r.Candidate.Tasks != 24 {
		t.Fatal("canceled submissions")
	}
	*c.Cap = 933887
	if _, err := Live(t.Context(), c); err == nil {
		t.Fatal("allowed over cap")
	}
	*c.Cap = 933888
	c.Models[1].KeyEnv = "LLMR_WHOLE_MISSING"
	t.Setenv("LLMR_WHOLE_MISSING", "")
	if _, err := Live(t.Context(), c); err == nil || calls.Load() != 0 {
		t.Fatal("partial dispatch before preflight")
	}
	c.Models[1].KeyEnv = ""
	for httpCode, reason := range map[int]string{401: "authorization", 403: "authorization", 429: "rate_limit", 0: "usage"} {
		code.Store(int32(httpCode))
		calls.Store(0)
		r, err := Live(t.Context(), c)
		if err != nil || r.Stopped != reason || calls.Load() != 1 || len(r.Rows) != 24 || r.Candidate.Tasks != 24 || r.Candidate.TotalUSD != nil || r.Baseline.Calls != 0 || r.Rows[0].Baseline.Status != "skipped" || r.Rows[23].Candidate.Status != "skipped" {
			t.Fatal("unexpected stop", err, r.Stopped, r.Candidate, r.Baseline)
		}
		if _, err := Review(r); err != nil {
			t.Fatal("rejected partial run", err)
		}
	}
}

func TestWholeTimeAndUnknownUsage(t *testing.T) {
	task := extract.Tasks()[0]
	var slow atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slow.Load() {
			io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
				t.Error("request was not canceled")
			}
			return
		}
		time.Sleep(12 * time.Millisecond)
		text, _ := json.Marshal(task.Example)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", text)
	}))
	defer s.Close()
	c := configured(s.URL + "/v1")
	c.FirstMS = 1
	client, err := chat.NewHTTP(c.Models[0].Base, "")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	late, stop := execute(t.Context(), c, c.Models[0], task, client)
	if stop != "" || !late.Correct || late.Success || late.OnTime || late.CostUSD != nil {
		t.Fatal(late, stop)
	}
	zero := 0.
	c.Models[0].InputRate, c.Models[0].OutputRate = &zero, &zero
	c.Models[0].Fixed = 123
	fixed, _ := execute(t.Context(), c, c.Models[0], task, client)
	if fixed.CostUSD == nil || *fixed.CostUSD != .000123 {
		t.Fatal(fixed)
	}
	slow.Store(true)
	c.TotalMS = 20
	expired, _ := execute(t.Context(), c, c.Models[0], task, client)
	if expired.Success || expired.Correct || expired.OnTime || len(expired.Turns) != 1 {
		t.Fatal("timeout counted as success")
	}
}

func TestWholeReviewRecalculatesAndRejectsDrift(t *testing.T) {
	s := httptest.NewServer(NewScript())
	defer s.Close()
	r, err := Live(t.Context(), configured(s.URL+"/v1"))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r)
	clone := func() Report {
		var c Report
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	copy := clone()
	copy.Candidate.Successful = 99
	copy.Rows[3].Candidate.Correct = true
	copy.Finding = "forged commentary"
	copy.Rows[0].Title = "forged task"
	got, err := Review(copy)
	if err != nil || !reflect.DeepEqual(got, r) {
		t.Fatal("trusted altered aggregates", err)
	}
	for _, change := range []func(*Report){
		func(r *Report) { r.Schema = "other" },
		func(r *Report) { r.Rows = r.Rows[:23] },
		func(r *Report) { r.Rows[0].Candidate.Turns[0].Action = "edit" },
		func(r *Report) { r.Rows[1].Baseline.Turns[1].Complete = false },
		func(r *Report) { r.Rows[1].Candidate.Status = "skipped" },
		func(r *Report) { r.Rows[0].Candidate.Edits = 2 },
		func(r *Report) { r.Candidate.Name = "<input>" },
		func(r *Report) { r.Rows[0].Candidate.Turns[1].Output = 100000 },
		func(r *Report) { r.Rows[0].Candidate.Turns[0].TotalMS = -1 },
		func(r *Report) { r.Rows[0].Candidate.Turns[1].TotalMS = 600000 },
		func(r *Report) { r.Rows[0].Candidate.Turns[2].FirstMS = 0 },
		func(r *Report) { r.Stopped = "usage" },
		func(r *Report) {
			r.Stopped = "canceled"
			r.Rows[2].Baseline = Result{Status: "skipped", Turns: []Turn{}}
		},
		func(r *Report) {
			r.Rows[0].Candidate.Turns[0].CostUSD = new(float64)
			*r.Rows[0].Candidate.Turns[0].CostUSD = -1
		},
	} {
		copy := clone()
		change(&copy)
		if _, err := Review(copy); err == nil {
			t.Fatal("accepted invalid report")
		}
	}
}

func TestWholeUsageAndProtocol(t *testing.T) {
	task := extract.Tasks()[0]
	answer, _ := json.Marshal(task.Example)
	for _, tc := range []struct {
		name, delta, usage, status string
		known                      bool
	}{
		{"zero output", "", `{"prompt_tokens":1,"completion_tokens":0}`, "passed", true},
		{"partial usage", "", `{"prompt_tokens":1}`, "passed", false},
		{"double usage", "", `{"prompt_tokens":99999,"completion_tokens":1}}` + "\n\ndata: " + `{"choices":[],"usage":{"prompt_tokens":1,"completion_tokens":2}`, "usage", false},
		{"empty tool", `,"tool_calls":[{"index":0}]`, `null`, "invalid", false},
		{"legacy function", `,"function_call":{"name":"other"}`, `null`, "invalid", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `data: {"choices":[{"delta":{"content":%s%s},"finish_reason":"stop"}],"usage":%s}`+"\n\ndata: [DONE]\n\n", answer, tc.delta, tc.usage)
			}))
			defer server.Close()
			c := configured(server.URL + "/v1")
			h, err := chat.NewHTTP(c.Models[0].Base, "")
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			r, stop := execute(t.Context(), c, c.Models[0], task, h)
			if r.Status != tc.status || (r.CostUSD != nil) != tc.known || (stop == "usage") != (tc.status == "usage") {
				t.Fatal(r, stop)
			}
			if tc.known && *r.CostUSD != .000001 {
				t.Fatal("incorrect partial charge")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			skipped, stop := execute(ctx, c, c.Models[0], task, h)
			if skipped.Status != "skipped" || stop != "canceled" || len(skipped.Turns) != 0 {
				t.Fatal("dispatch before cancellation")
			}
		})
	}
}
