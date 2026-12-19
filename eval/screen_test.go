package eval

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAllControls(t *testing.T) {
	s, err := RunControls(t.Context())
	if err != nil || s.Passed != 30 || s.Accepted != 28 || s.Rejected != 28 || s.Recovery != 2 {
		t.Fatal(err, s)
	}
	ids := map[string]bool{}
	for _, row := range s.Rows {
		if ids[row.ID] || !row.Passed {
			t.Error(row)
		}
		ids[row.ID] = true
	}
	if s.Families["invoice"] != 12 || s.Families["code"] != 12 || s.Families["challenge"] != 4 || s.Rows[28].Attempts != 0 || s.Rows[29].Attempts != 1 {
		t.Fatal(s)
	}
}

func config(base string) Config {
	price := 1.0
	cap := int64(1000000)
	return Config{Cap: &cap, FirstMS: 2000, TotalMS: 5000, MaxOutput: 512, Models: []Model{{Name: "test", Model: "unit", Base: base, InputRate: &price, OutputRate: &price}}}
}

func TestAdmissionBeforeAnyCall(t *testing.T) {
	var n atomic.Int64
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { n.Add(1) }))
	defer s.Close()
	c := config(s.URL + "/v1")
	preview, err := c.Preview()
	if err != nil || preview.Ceiling != 32*(4096+512) || !preview.WithinCap {
		t.Fatal(preview, err)
	}
	*c.Cap = preview.Ceiling - 1
	if _, err := RunLive(t.Context(), c); err == nil {
		t.Error("insufficient cap accepted")
	}
	c = config(s.URL + "/v1")
	second := c.Models[0]
	second.Name = "second"
	second.KeyEnv = "LLMR_MISSING"
	t.Setenv(second.KeyEnv, "")
	c.Models = append(c.Models, second)
	if _, err := RunLive(t.Context(), c); err == nil {
		t.Error("missing credentials accepted")
	}
	if n.Load() != 0 {
		t.Error("requests occurred before preflight")
	}
	for _, alter := range []func(*Config){
		func(c *Config) { c.Models[0].InputRate = nil },
		func(c *Config) { *c.Models[0].OutputRate = -1 },
		func(c *Config) { c.Models[0].Base = "http://remote.invalid" },
		func(c *Config) { c.Cap = nil },
		func(c *Config) { c.Models = append(c.Models, c.Models[0]) },
	} {
		c = config(s.URL)
		alter(&c)
		if _, err := c.Preview(); err == nil {
			t.Fatal("accepted invalid preview")
		}
	}
}

func TestLiveRunnerAgainstLoopback(t *testing.T) {
	const secret = "mock-credential-for-test"
	t.Setenv("LLMR_TEST_KEY", secret)
	var n atomic.Int64
	trial := trials()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(n.Add(1)) - 1
		if i >= len(trial) {
			t.Error("extra call")
			w.WriteHeader(400)
			return
		}
		var sent request
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if d.Decode(&sent) != nil || !sent.Stream || sent.Model != "unit" || sent.MaxTokens != 512 || r.Header.Get("Authorization") != "Bearer "+secret || sent.Messages[0] != trial[i].Messages[0] {
			t.Error("wrong request")
		}
		text := trial[i].Example
		if i == 0 || i == 28 {
			text = trial[i].Wrong
		}
		b, _ := json.Marshal(text)
		fmt.Fprintf(w, "data: "+`{"choices":[{"delta":{"content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":40,"completion_tokens":10}}`+"\n\ndata: [DONE]\n\n", b)
	}))
	defer s.Close()
	c := config(s.URL + "/v1")
	c.Models[0].KeyEnv = "LLMR_TEST_KEY"
	report, err := RunLive(t.Context(), c)
	if err != nil || len(report.Results) != 32 || n.Load() != 32 {
		t.Fatal(err, n.Load())
	}
	all := report.Scores[0]
	if all.Tasks != 28 || all.Correct != 27 || all.Successful != 27 || *all.Total != 1400 || *all.PerSuccess != 1400.0/27 || report.RepeatChanges != 1 {
		t.Fatalf("%+v changes=%d", all, report.RepeatChanges)
	}
	b, _ := json.Marshal(report)
	for _, private := range []string{secret, "invoice_number", "replacement", "Northwind Paper"} {
		if strings.Contains(string(b), private) {
			t.Error("report leaked private field")
		}
	}
}

func TestPairedOpportunityAndUnknown(t *testing.T) {
	costA, costB := int64(100), int64(20)
	models := []Model{{Name: "a"}, {Name: "b"}}
	r := Live{Results: []Trial{
		{ID: "one", Name: "a", Family: "code", Correct: true, OnTime: true, Cost: &costA},
		{ID: "one", Name: "b", Family: "code", Correct: true, OnTime: true, Cost: &costB},
		{ID: "two", Name: "a", Family: "code", Correct: true, OnTime: false, Cost: &costA},
		{ID: "two", Name: "b", Family: "code", Correct: true, OnTime: true, Cost: &costB},
	}}
	r.summarize(models)
	a := r.Ceiling[0]
	if a.Solved != 2 || a.Extra != 1 || *a.MatchedSavings != 0.8 || *r.Scores[0].PerSuccess != 200 {
		t.Fatal(a)
	}
	r = Live{Results: r.Results}
	r.Results[0].Cost = nil
	r.summarize(models)
	if r.Scores[0].PerSuccess != nil || r.Ceiling[1].MatchedSavings != nil {
		t.Fatal("unknown cost was treated as free")
	}
}

func TestStopOnUnauthorizedOrExcessUsage(t *testing.T) {
	for _, status := range []int{401, 403, 429, 200} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, "data: "+`{"choices":[{"delta":{"content":"a"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10000,"completion_tokens":3}}`+"\n\ndata: [DONE]\n\n")
		}))
		r, err := RunLive(t.Context(), config(s.URL))
		s.Close()
		if len(r.Results) != 1 || err == nil {
			t.Fatal(status, err, len(r.Results))
		}
	}
}
