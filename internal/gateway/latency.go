package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"runtime"
	"runtime/metrics"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"llmr.local/internal/chat"
	"llmr.local/pkg/route"
)

type LatencyPercentiles struct {
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
}

type LatencyPath struct {
	ColdMS     float64            `json:"cold_ms"`
	Sent       int                `json:"sent"`
	Errors     int                `json:"errors"`
	OnTime     int                `json:"on_time"`
	Attempts   int                `json:"attempts"`
	RPS        float64            `json:"rps"`
	First      LatencyPercentiles `json:"first"`
	Total      LatencyPercentiles `json:"total"`
	Lag        LatencyPercentiles `json:"lag"`
	CPUSeconds float64            `json:"cpu_seconds"`
	AllocBytes uint64             `json:"alloc_bytes"`
}

type LatencyReport struct {
	Schema      string      `json:"schema"`
	Preset      string      `json:"preset"`
	Bytes       int         `json:"bytes"`
	Deployments int         `json:"deployments"`
	Rate        int         `json:"rate"`
	Count       int         `json:"count"`
	Clock       string      `json:"clock"`
	Direct      LatencyPath `json:"direct"`
	Gateway     LatencyPath `json:"gateway"`
	DeltaP95MS  *float64    `json:"delta_p95_ms"`
	Valid       bool        `json:"valid"`
}

const (
	latencyDeployments = 20
	latencyPinned      = "m019"
	latencyWarmups     = 20
	latencyConcurrency = 16
	latencyDeadline    = 3 * time.Second
)

type latencyPreset struct{ size, count, rate int }

var latencyPresets = map[string]latencyPreset{
	"quick":    {4096, 100, 100},
	"standard": {4096, 500, 100},
	"large":    {128 << 10, 150, 100},
	"long":     {1 << 20, 100, 100},
	"burst":    {4096, 500, 1000},
}

// Both client bodies have exactly size bytes. Canonical key ordering also
// lets the stub verify that the forwarded request matches the direct body.
func latencyBody(model string, size int) []byte {
	const template = `{"max_tokens":64,"messages":[{"role":"user","content":"PAD"}],"model":"%s","stream":true,"stream_options":{"include_usage":true}}`
	body := fmt.Sprintf(template, model)
	return []byte(strings.Replace(body, "PAD", strings.Repeat("x", size-len(body)+3), 1))
}

type latencyStub struct {
	key      string
	request  []byte
	attempts atomic.Int64
}

func (s *latencyStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.attempts.Add(1)
	if !matches(bearer(r), s.key) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(len(s.request))+1))
	if err != nil || !bytes.Equal(body, s.request) || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "text/event-stream" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []string{
		`{"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{"content":"o"},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{"content":"k"},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":31,"completion_tokens":7,"total_tokens":38}}`,
		`[DONE]`,
	} {
		if r.Context().Err() != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", event); err != nil {
			return
		}
		if http.NewResponseController(w).Flush() != nil {
			return
		}
	}
}

// The client stops at [DONE]. Wait for active handlers before switching
// paths so receipt writes and upstream cleanup don't spill into the next
// path's resource counters. Each listener has its own barrier.
type latencyActivity struct{ sync.RWMutex }

func (a *latencyActivity) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.RLock()
		defer a.RUnlock()
		h.ServeHTTP(w, r)
	})
}

func (a *latencyActivity) drain() {
	a.Lock()
	a.Unlock()
}

type latencySamples struct {
	path              LatencyPath
	first, total, lag []float64
	elapsed           time.Duration
}

type latencyTarget struct {
	client chat.Transport
	body   []byte
	latencySamples
}

func latencySuccess(r chat.Result) bool {
	return r.Err == nil && r.Done && r.Text == "ok" && r.Finish == "stop" && r.UsageKnown &&
		r.Input == 31 && r.Output == 7 && !r.HasTool && r.ToolName == "" && r.ToolID == "" &&
		r.ToolArgs == "" && r.FirstMS > 0 && r.TotalMS >= r.FirstMS
}

func (t *latencyTarget) warm(ctx context.Context) chat.Result {
	req, cancel := context.WithTimeout(ctx, latencyDeadline)
	defer cancel()
	return chat.Run(req, t.client, t.body, false)
}

func latencyCounters() (float64, uint64) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	s := []metrics.Sample{{Name: "/cpu/classes/user:cpu-seconds"}}
	metrics.Read(s)
	return s[0].Value.Float64(), mem.TotalAlloc
}

func latencyStats(values []float64) LatencyPercentiles {
	if len(values) == 0 {
		return LatencyPercentiles{}
	}
	sort.Float64s(values)
	q := func(p float64) float64 { return values[int(math.Ceil(p*float64(len(values))))-1] }
	return LatencyPercentiles{P50: q(.50), P95: q(.95), P99: q(.99)}
}

func (s *latencySamples) finish() LatencyPath {
	s.path.First = latencyStats(s.first)
	s.path.Total = latencyStats(s.total)
	s.path.Lag = latencyStats(s.lag)
	if s.elapsed > 0 {
		s.path.RPS = float64(len(s.first)) / s.elapsed.Seconds()
	}
	return s.path
}

type latencySample struct {
	lag    float64
	sent   bool
	result chat.Result
}

func latencyWait(ctx context.Context, until time.Time) bool {
	if delay := time.Until(until); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return false
		}
	}
	return ctx.Err() == nil
}

// Arrival times stay independent of service time. The bounded number of
// workers makes overload visible as dispatch lag and missed deadlines.
func (t *latencyTarget) measure(ctx context.Context, count, rate int, stub *latencyStub, drain func()) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, latencyConcurrency)
	results := make([]latencySample, count)
	attempts := stub.attempts.Load()
	cpu, allocated := latencyCounters()
	start := time.Now()
	// Use the same high-resolution clock as the streams. On Windows a
	// dispatch and its scheduled arrival can fit inside one time.Now tick.
	elapsedMS := chat.Stopwatch()
	assigned := 0
dispatch:
	for i := range results {
		scheduled := start.Add(time.Duration(i) * time.Second / time.Duration(rate))
		if !latencyWait(ctx, scheduled) {
			break
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			break dispatch
		}
		assigned++
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			sample := &results[i]
			sample.lag = max(0, elapsedMS()-float64(i)*1000/float64(rate))
			req, cancel := context.WithDeadline(ctx, scheduled.Add(latencyDeadline))
			defer cancel()
			if req.Err() == nil {
				sample.sent = true
				sample.result = chat.Run(req, t.client, t.body, false)
			}
		}()
	}
	wg.Wait()
	drain()
	t.elapsed += time.Duration(elapsedMS() * float64(time.Millisecond))
	finalCPU, finalAllocated := latencyCounters()
	t.path.CPUSeconds += max(0, finalCPU-cpu)
	t.path.AllocBytes += finalAllocated - allocated
	t.path.Attempts += int(stub.attempts.Load() - attempts)
	for _, s := range results[:assigned] {
		t.lag = append(t.lag, s.lag)
		if s.sent {
			t.path.Sent++
		}
		if !s.sent || !latencySuccess(s.result) {
			t.path.Errors++
			continue
		}
		t.first = append(t.first, s.result.FirstMS)
		t.total = append(t.total, s.result.TotalMS)
		if s.lag+s.result.FirstMS <= 1000 && s.lag+s.result.TotalMS <= 3000 {
			t.path.OnTime++
		}
	}
	t.path.Errors += count - assigned
}

func (r *LatencyReport) validate(warmOK bool) {
	r.Valid = warmOK && r.Count > 0
	for _, p := range []LatencyPath{r.Direct, r.Gateway} {
		r.Valid = r.Valid && p.Sent == r.Count && p.Errors == 0 && p.Attempts == r.Count
	}
	r.DeltaP95MS = nil
	if r.Valid {
		delta := r.Gateway.First.P95 - r.Direct.First.P95
		r.DeltaP95MS = &delta
	}
}

// measureLatency owns all state, endpoints and credentials used by the
// experiment. Only the real Chat Completions inference route is exposed.
func measureLatency(ctx context.Context, preset string) (LatencyReport, error) {
	p, ok := latencyPresets[preset]
	if !ok {
		return LatencyReport{}, errors.New("unknown latency preset")
	}
	if err := ctx.Err(); err != nil {
		return LatencyReport{}, err
	}
	r := LatencyReport{Schema: "llmr.latency.v1", Preset: preset, Bytes: p.size, Count: p.count, Rate: p.rate, Deployments: latencyDeployments, Clock: chat.Clock}
	dir, err := os.MkdirTemp("", "llmr-latency-")
	if err != nil {
		return r, err
	}
	defer os.RemoveAll(dir)
	mock, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return r, err
	}
	defer mock.Close()
	stub := &latencyStub{request: latencyBody(latencyPinned, p.size), key: token("latency_")}
	var upstreamActivity, gatewayActivity latencyActivity
	stopMock := serveTestPath(mock, upstreamActivity.wrap(stub))
	defer stopMock()
	base := "http://" + mock.Addr().String() + "/v1"
	via, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return r, err
	}
	defer via.Close()
	g, err := Open(dir, via.Addr().String())
	if err != nil {
		return r, err
	}
	defer g.Close()
	g.store.cfg = settings{Profile: route.Profile{LocalOnly: true, Pinned: latencyPinned}}
	for i := range latencyDeployments {
		name := fmt.Sprintf("m%03d", i)
		m, err := (ModelInput{ID: name, Kind: "custom", Model: name, BaseURL: base}).validate()
		if err != nil {
			return r, err
		}
		m.Verified, m.Temporary = true, true
		g.store.cfg.Models = append(g.store.cfg.Models, m)
		g.store.temporary[name] = stub.key
	}
	stopGateway := serveTestPath(via, gatewayActivity.wrap(g))
	defer stopGateway()
	direct, err := chat.NewHTTP(base, stub.key)
	if err != nil {
		return r, err
	}
	defer direct.Close()
	gateway, err := chat.NewHTTP(g.base+"/v1", g.store.key)
	if err != nil {
		return r, err
	}
	defer gateway.Close()
	drain := func() {
		gatewayActivity.drain()
		upstreamActivity.drain()
	}
	paths := []*latencyTarget{{client: direct, body: stub.request}, {client: gateway, body: latencyBody("auto", p.size)}}
	warmOK := true
	for _, t := range paths {
		before := stub.attempts.Load()
		cold := t.warm(ctx)
		drain()
		t.path.ColdMS = cold.TotalMS
		warmOK = warmOK && latencySuccess(cold) && stub.attempts.Load()-before == 1
		if err := ctx.Err(); err != nil {
			return r, err
		}
	}
	for _, t := range paths {
		for range latencyWarmups {
			before := stub.attempts.Load()
			result := t.warm(ctx)
			drain()
			warmOK = warmOK && latencySuccess(result) && stub.attempts.Load()-before == 1
			if err := ctx.Err(); err != nil {
				return r, err
			}
		}
	}
	for block := range 2 {
		for side := range paths {
			paths[(side+block)%len(paths)].measure(ctx, p.count/2, p.rate, stub, drain)
			if err := ctx.Err(); err != nil {
				return r, err
			}
		}
	}
	r.Direct, r.Gateway = paths[0].finish(), paths[1].finish()
	r.validate(warmOK)
	return r, nil
}
