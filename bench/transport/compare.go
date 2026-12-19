package transport

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http/httptest"
	"runtime"
	"runtime/metrics"
	"sort"
	"sync"
	"time"

	"llmr.local/internal/chat"
)

type Factory func(base string) (chat.Transport, error)

type Check struct {
	Case            string `json:"case"`
	Passed          bool   `json:"passed"`
	Attempts        int64  `json:"attempts"`
	WireBytes       int64  `json:"wire_bytes"`
	WireMatch       bool   `json:"required_fields_preserved"`
	LimitTranslated bool   `json:"translated_max_tokens,omitempty"`
	Canceled        bool   `json:"upstream_canceled,omitempty"`
	Error           string `json:"observed_error,omitempty"`
	chat.Trace
}

type Percentiles struct {
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
}

type Load struct {
	WireMismatches int         `json:"model_rounds_with_wire_mismatch"`
	Sent           int         `json:"sent"`
	Errors         int         `json:"errors"`
	Attempts       int64       `json:"upstream_attempts"`
	RPS            float64     `json:"completed_per_second"`
	First          Percentiles `json:"first_output_ms"`
	Total          Percentiles `json:"completion_ms"`
	Queue          Percentiles `json:"scheduler_lag_ms"`
	UserCPU        float64     `json:"go_user_cpu_seconds_estimate"`
	Alloc          uint64      `json:"process_allocated_bytes"`
}

type Path struct {
	Name       string  `json:"transport"`
	ColdMS     float64 `json:"first_call_ms"`
	Checks     []Check `json:"checks"`
	Load       Load    `json:"load"`
	Conformant bool    `json:"conformant"`
}

type Comparison struct {
	Clock          string   `json:"request_clock"`
	Destination    string   `json:"destination"`
	Size           int      `json:"request_bytes"`
	Deployments    int      `json:"model_ids"`
	Rate           int      `json:"target_requests_per_second"`
	Rounds         int      `json:"alternating_rounds"`
	Paths          []Path   `json:"paths"`
	DeltaP95       *float64 `json:"sdk_minus_direct_p95_ms,omitempty"`
	Recommendation string   `json:"recommendation"`
}

var cases = []string{"delayed", "schema", "tool", "disconnect", "cut", "missing_terminal", "missing_done", "outage"}

const models = 20

func check(ctx context.Context, t chat.Transport, p *probe) Check {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	before := p.attempts.Load()
	r := chat.Run(ctx, t, p.request, p.name == "disconnect")
	ok := r.Err == nil && r.Done && r.Input == 31 && r.Output == 7
	switch p.name {
	case "delayed":
		ok = ok && r.Text == "ok" && r.FirstMS >= 30 && r.Finish == "stop"
	case "schema":
		ok = ok && r.Text == `{"value":7}` && r.Finish == "stop"
	case "tool":
		ok = ok && r.ToolName == "record" && r.ToolID == "call_1" && r.ToolArgs == `{"value":7}` && r.Finish == "tool_calls"
	case "disconnect":
		deadline := time.Now().Add(500 * time.Millisecond)
		for !p.canceled.Load() && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		ok = r.Err != nil && !r.Done && r.Text == "first" && r.TotalMS < 500 && p.canceled.Load()
	case "cut", "missing_terminal", "missing_done":
		ok = r.Err != nil && !r.Done && r.FirstMS > 0
	case "outage":
		ok = r.Err != nil && !r.Done && r.FirstMS == 0
	}
	attempts := p.attempts.Load() - before
	c := Check{Case: p.name, Passed: ok && attempts == 1 && !p.badWire.Load(), Attempts: attempts, WireBytes: p.wireBytes.Load(), WireMatch: attempts > 0 && !p.badWire.Load(), LimitTranslated: p.renamedLimit.Load(), Canceled: p.canceled.Load(), Trace: r.Trace}
	if r.Err != nil {
		c.Error = r.Err.Error()
	}
	return c
}

func stats(values []float64) Percentiles {
	if len(values) == 0 {
		return Percentiles{}
	}
	sort.Float64s(values)
	q := func(p float64) float64 { return values[int(math.Ceil(float64(len(values))*p))-1] }
	return Percentiles{q(.50), q(.95), q(.99)}
}

type samples struct {
	first, total, lag []float64
	elapsed           time.Duration
	load              Load
}

func counters() (float64, uint64) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	s := []metrics.Sample{{Name: "/cpu/classes/user:cpu-seconds"}}
	metrics.Read(s)
	return s[0].Value.Float64(), m.TotalAlloc
}

func (s *stub) count() int64 {
	n := s.unknown.Load()
	for _, p := range s.probes {
		n += p.attempts.Load()
	}
	return n
}

// Issue work against an absolute schedule, so provider time cannot pace the
// experiment. Record late dispatch separately from the client call duration.
func (a *samples) measure(ctx context.Context, t chat.Transport, s *stub, bodies [][]byte, n, rate int) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	// Bound memory even for 1 MiB saturation experiments. A backlog appears
	// in scheduler_lag_ms instead of growing the number of goroutines.
	slots := make(chan struct{}, 32)
	for i := range models {
		s.probes[fmt.Sprintf("model-%02d", i)].badWire.Store(false)
	}
	before := s.count()
	cpu, allocated := counters()
	start := time.Now()
	for i := 0; i < n; i++ {
		scheduled := start.Add(time.Duration(i) * time.Second / time.Duration(rate))
		if d := time.Until(scheduled); d > 0 {
			time.Sleep(d)
		}
		if ctx.Err() != nil {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			lag := chat.Millis(time.Since(scheduled))
			req, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			r := chat.Run(req, t, bodies[i%models], false)
			mu.Lock()
			defer mu.Unlock()
			a.load.Sent++
			a.lag = append(a.lag, lag)
			if r.Err != nil || !r.Done || r.Text != "ok" || r.Finish != "stop" || r.Input != 31 || r.Output != 7 {
				a.load.Errors++
				return
			}
			a.first = append(a.first, r.FirstMS)
			a.total = append(a.total, r.TotalMS)
		}()
	}
	wg.Wait()
	a.elapsed += time.Since(start)
	endCPU, endAllocated := counters()
	a.load.Alloc += endAllocated - allocated
	a.load.UserCPU += endCPU - cpu
	a.load.Attempts += s.count() - before
	for i := range models {
		if s.probes[fmt.Sprintf("model-%02d", i)].badWire.Load() {
			a.load.WireMismatches++
		}
	}
}

func Compare(ctx context.Context, sdk Factory, size, count, rate int) (Comparison, error) {
	if size < 4096 || size > 1<<20 || count < models || count > 10000 || rate < 1 || rate > 1000 {
		return Comparison{}, errors.New("expected 4096..1048576 bytes, 20..10000 samples per path and 1..1000 requests/s")
	}
	var bodies [][]byte
	s := &stub{probes: make(map[string]*probe)}
	for _, name := range cases {
		s.probes[name] = newProbe(name, size)
	}
	for i := 0; i < models; i++ {
		name := fmt.Sprintf("model-%02d", i)
		p := newProbe(name, size)
		s.probes[name] = p
		bodies = append(bodies, p.request)
	}
	server := httptest.NewServer(s)
	defer server.Close()
	base := server.URL + "/v1"
	direct, err := chat.NewHTTP(base, "llmr-test-key")
	if err != nil {
		return Comparison{}, err
	}
	defer direct.Close()
	clients := []chat.Transport{direct}
	c := Comparison{Destination: base + "/chat/completions", Size: size, Deployments: models, Rate: rate, Rounds: 2, Paths: []Path{{Name: "direct"}}}
	c.Clock = chat.Clock
	if sdk != nil {
		client, err := sdk(base)
		if err != nil {
			return Comparison{}, err
		}
		defer client.Close()
		clients = append(clients, client)
		c.Paths = append(c.Paths, Path{Name: "bifrost"})
	}
	groups := make([]samples, len(clients))
	for i, t := range clients {
		path := &c.Paths[i]
		path.Conformant = true
		for j, b := range bodies {
			warm, cancel := context.WithTimeout(ctx, 3*time.Second)
			r := chat.Run(warm, t, b, false)
			cancel()
			if j == 0 {
				path.ColdMS = r.TotalMS
			}
			if r.Err != nil || !r.Done || r.Text != "ok" {
				path.Conformant = false
				break
			}
		}
		for _, name := range cases {
			p := s.probes[name]
			p.canceled.Store(false)
			p.badWire.Store(false)
			p.renamedLimit.Store(false)
			row := check(ctx, t, p)
			path.Checks = append(path.Checks, row)
			path.Conformant = path.Conformant && row.Passed
			if ctx.Err() != nil {
				return c, ctx.Err()
			}
		}
	}
	for round := 0; round < c.Rounds; round++ {
		n := count / 2
		if round == 1 {
			n = count - n
		}
		for k := range clients {
			i := (k + round) % len(clients)
			groups[i].measure(ctx, clients[i], s, bodies, n, rate)
			if ctx.Err() != nil {
				return c, ctx.Err()
			}
		}
	}
	for i, a := range groups {
		path := &c.Paths[i]
		path.Load = a.load
		path.Load.RPS = float64(len(a.first)) / a.elapsed.Seconds()
		path.Load.First = stats(a.first)
		path.Load.Total = stats(a.total)
		path.Load.Queue = stats(a.lag)
		path.Conformant = path.Conformant && a.load.Errors == 0 && a.load.WireMismatches == 0 && a.load.Attempts == int64(count)
	}
	c.Recommendation = "Direct only. SDK was not compared."
	if !c.Paths[0].Conformant {
		c.Recommendation = "Investigate the direct baseline before selecting a transport."
	} else if sdk != nil {
		b := c.Paths[1]
		if b.Load.Sent > b.Load.Errors {
			delta := b.Load.First.P95 - c.Paths[0].Load.First.P95
			c.DeltaP95 = &delta
		}
		switch {
		case !b.Conformant:
			c.Recommendation = "Keep direct HTTP for this contract. Review failed SDK checks."
		case *c.DeltaP95 > 5:
			c.Recommendation = "Keep direct HTTP. SDK exceeds the 5 ms adapter budget."
		default:
			c.Recommendation = "SDK qualifies for these fixtures only. Verify provider-specific features before expansion."
		}
	}
	return c, nil
}
