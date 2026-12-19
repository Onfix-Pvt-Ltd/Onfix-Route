package agentbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func openTurn(t *testing.T) *Bridge {
	t.Helper()
	b, err := New(t.Context(), "Review the selected change.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b
}

func TestMCPHandoff(t *testing.T) {
	b := openTurn(t)
	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{},"clientInfo":{"name":"offline","version":"1"},"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"submit_result","arguments":{"summary":"Too soon"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_task","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"submit_result","arguments":{"summary":"password=internalExample"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"submit_result","arguments":{"summary":"Done","recipient":"other"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"submit_result","arguments":{"summary":"Done","summary":"Twice"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"submit_result","arguments":{"summary":"Fixed the issue."}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"submit_result","arguments":{"summary":"Duplicate"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9}}`,
	}
	var output bytes.Buffer
	if err := Serve(t.Context(), b.Endpoint(), b.Secret(), strings.NewReader(strings.Join(requests, "\n")), &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "internalExample") || strings.Contains(output.String(), b.Secret()) {
		t.Fatal("sensitive output")
	}
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 9 {
		t.Fatalf("got %d responses", len(lines))
	}
	var replies []struct {
		ID     int
		Error  json.RawMessage
		Result struct {
			ProtocolVersion string
			Tools           []struct{ Name string }
			Content         []struct{ Text string }
			IsError         bool
		}
	}
	if err := json.Unmarshal([]byte("["+strings.Join(lines, ",")+"]"), &replies); err != nil {
		t.Fatal(err)
	}
	for i, r := range replies {
		if r.ID != i+1 && !(i == 6 && r.ID == 0) {
			t.Fatalf("wrong ID for response %d", i)
		}
	}
	tools := replies[1].Result.Tools
	if replies[0].Result.ProtocolVersion != "2025-06-18" || len(tools) != 2 || tools[0].Name != "get_task" || tools[1].Name != "submit_result" {
		t.Fatal("unexpected negotiated version or tools")
	}
	if !replies[2].Result.IsError || replies[3].Result.Content[0].Text != b.brief || !replies[4].Result.IsError ||
		replies[5].Error == nil || replies[6].Error == nil || replies[7].Result.IsError || !replies[8].Result.IsError {
		t.Fatal("unexpected call responses")
	}
	select {
	case <-b.PickedUp():
	default:
		t.Fatal("no pickup")
	}
	select {
	case text := <-b.Result():
		if text != "Fixed the issue." {
			t.Fatal("unexpected handoff")
		}
	default:
		t.Fatal("no handoff")
	}
	select {
	case <-b.Result():
		t.Fatal("duplicate handoff")
	default:
	}
}

func TestTurnGuards(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b, err := New(ctx, "A local task.")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	client := &http.Client{Transport: &http.Transport{}}
	defer client.CloseIdleConnections()
	send := func(path, body, secret string, origin bool) (int, string) {
		req, err := http.NewRequest(http.MethodPost, "http://"+b.Endpoint()+path, strings.NewReader(body))
		if err != nil {
			return 0, ""
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		if origin {
			req.Header.Set("Origin", "null")
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, ""
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	for _, cfg := range []struct {
		token  string
		origin bool
	}{{"", false}, {"invalid", false}, {b.Secret(), true}} {
		if status, text := send("/task", "", cfg.token, cfg.origin); status != 403 || text != "" {
			t.Fatal("unauthorized pickup")
		}
	}
	select {
	case <-b.PickedUp():
		t.Fatal("unexpected pickup")
	default:
	}
	if status, _ := send("/task", "", b.Secret(), false); status != 200 {
		t.Fatal("pickup failed")
	}
	for _, bad := range []string{"", "hidden\u200bvalue", b.Secret(), strings.Repeat("界", 2001), strings.Repeat("a", maxTextBytes+1)} {
		if status, _ := send("/result", bad, b.Secret(), false); status != 400 {
			t.Fatalf("expected rejected input, got %d", status)
		}
	}
	var wg sync.WaitGroup
	var count atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if status, _ := send("/result", strings.Repeat("界", 2000), b.Secret(), false); status == 204 {
				count.Add(1)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal("concurrent submissions did not have one winner")
	}
	cancel()
	if status, _ := send("/task", "", b.Secret(), false); status == 200 {
		t.Fatal("expired turn accepted")
	}
}

func TestBoundsAndEndpoint(t *testing.T) {
	for _, bad := range []string{"", "hidden\u200bvalue", "password=internalExample", strings.Repeat("a", 8001)} {
		if b, err := New(t.Context(), bad); err == nil {
			b.Close()
			t.Fatal("accepted invalid brief")
		}
	}
	b := openTurn(t)
	for _, endpoint := range []string{"localhost:80", "127.0.0.1:080", "http://" + b.Endpoint(), "[::1]:80", "127.0.0.1:0", "127.0.0.1:80/other"} {
		if Serve(t.Context(), endpoint, b.Secret(), strings.NewReader(""), io.Discard) == nil {
			t.Fatal("accepted invalid endpoint")
		}
	}
	if Serve(t.Context(), b.Endpoint(), b.Secret(), strings.NewReader(strings.Repeat("a", 128<<10)), io.Discard) == nil {
		t.Fatal("accepted oversized frame")
	}
}

func TestExpiredTurnAndRedirect(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	b, err := New(ctx, "A task that expires.")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	cancel()
	var forwarded atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded.Store(true)
	}))
	defer destination.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	for _, endpoint := range []string{b.Endpoint(), strings.TrimPrefix(redirect.URL, "http://")} {
		var output bytes.Buffer
		input := `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"offline","version":"1"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":"call","method":"tools/call","params":{"name":"get_task"}}`
		if err := Serve(t.Context(), endpoint, b.Secret(), strings.NewReader(input), &output); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(output.String(), `"isError":true`) || strings.Contains(output.String(), b.brief) {
			t.Fatal("unavailable endpoint accepted")
		}
	}
	if forwarded.Load() {
		t.Fatal("request followed redirect")
	}
}
