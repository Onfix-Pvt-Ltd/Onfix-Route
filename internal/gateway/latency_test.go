package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"llmr.local/internal/chat"
)

func TestLatencyQuick(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := measureLatency(ctx, "quick")
	if err != nil {
		t.Fatal(err)
	}
	if r.Schema != "llmr.latency.v1" || r.Preset != "quick" || r.Bytes != 4096 || r.Deployments != 20 || r.Rate != 100 || r.Count != 100 || r.Clock != chat.Clock {
		t.Fatalf("unexpected experiment metadata: %+v", r)
	}
	for _, path := range []LatencyPath{r.Direct, r.Gateway} {
		if path.Sent != 100 || path.Attempts != 100 || path.Errors != 0 || path.OnTime < 0 || path.OnTime > path.Sent {
			t.Fatalf("unexpected measured request counts: %+v", path)
		}
		if path.ColdMS <= 0 || path.RPS <= 0 || path.CPUSeconds < 0 || path.AllocBytes == 0 {
			t.Fatalf("missing measurements: %+v", path)
		}
		for _, q := range []LatencyPercentiles{path.First, path.Total, path.Lag} {
			if q.P50 < 0 || q.P95 < q.P50 || q.P99 < q.P95 {
				t.Fatalf("invalid percentile ordering: %+v", q)
			}
		}
		if path.First.P95 <= 0 || path.Total.P95 < path.First.P95 {
			t.Fatalf("missing successful stream timings: %+v", path)
		}
	}
	if !r.Valid || r.DeltaP95MS == nil || *r.DeltaP95MS != r.Gateway.First.P95-r.Direct.First.P95 {
		t.Fatalf("invalid p95 comparison: %+v", r)
	}
}

func TestLatencyPresets(t *testing.T) {
	want := map[string]latencyPreset{
		"quick":    {4096, 100, 100},
		"standard": {4096, 500, 100},
		"large":    {128 << 10, 150, 100},
		"long":     {1 << 20, 100, 100},
		"burst":    {4096, 500, 1000},
	}
	for name, p := range want {
		if latencyPresets[name] != p {
			t.Fatalf("unexpected preset %s: %+v", name, latencyPresets[name])
		}
		for _, model := range []string{"auto", latencyPinned} {
			body := latencyBody(model, p.size)
			if len(body) != p.size || !json.Valid(body) {
				t.Fatalf("invalid %s body for %s", name, model)
			}
		}
	}
	if _, err := measureLatency(context.Background(), "unknown"); err == nil {
		t.Fatal("unknown preset accepted")
	}
}

func latencyTestClient(t *testing.T, handler http.Handler, key string) *chat.HTTP {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(serveTestPath(l, handler))
	client, err := chat.NewHTTP("http://"+l.Addr().String()+"/v1", key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestLatencyFailedSamples(t *testing.T) {
	stub := &latencyStub{key: "expected-key", request: latencyBody(latencyPinned, 4096)}
	client := latencyTestClient(t, stub, "wrong-key")
	target := latencyTarget{client: client, body: stub.request}
	target.measure(context.Background(), 4, 100, stub, func() {})
	p := target.finish()
	if p.Sent != 4 || p.Attempts != 4 || p.Errors != 4 || p.OnTime != 0 || p.RPS != 0 || p.First != (LatencyPercentiles{}) || p.Total != (LatencyPercentiles{}) {
		t.Fatalf("failed calls counted as successful: %+v", p)
	}
	good := LatencyPath{Sent: 4, Attempts: 4}
	for _, test := range []struct {
		path   LatencyPath
		warmOK bool
	}{
		{p, true},
		{LatencyPath{Sent: 4, Attempts: 5}, true},
		{LatencyPath{Sent: 3, Attempts: 3, Errors: 1}, true},
		{good, false},
	} {
		r := LatencyReport{Count: 4, Direct: good, Gateway: test.path}
		r.validate(test.warmOK)
		if r.Valid || r.DeltaP95MS != nil {
			t.Fatalf("failed comparison exposed a delta: %+v", r)
		}
	}
}

func TestLatencyCancellation(t *testing.T) {
	stub := &latencyStub{request: latencyBody(latencyPinned, 4096)}
	start := make(chan struct{})
	stopped := make(chan struct{})
	client := latencyTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stub.attempts.Add(1)
		io.Copy(io.Discard, r.Body)
		close(start)
		<-r.Context().Done()
		close(stopped)
	}), "key")
	target := latencyTarget{client: client, body: stub.request}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		target.measure(ctx, 100, 1, stub, func() {})
		close(done)
	}()
	select {
	case <-start:
		cancel()
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached upstream")
	}
	for _, wait := range []<-chan struct{}{done, stopped} {
		select {
		case <-wait:
		case <-time.After(5 * time.Second):
			t.Fatal("cancellation did not stop both client and upstream")
		}
	}
	if p := target.finish(); p.Sent != 1 || p.Attempts != 1 || p.Errors != 100 || p.OnTime != 0 {
		t.Fatalf("canceled assignments missing from accounting: %+v", p)
	}
	if _, err := measureLatency(ctx, "quick"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled trial returned %v", err)
	}
}
