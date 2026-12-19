package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"llmr.local/eval/whole"
	"llmr.local/pkg/route"
)

// The web workflow never accepts endpoint configuration or live consent.
func (g *Gateway) wholeTasks(w http.ResponseWriter, r *http.Request) {
	var in map[string]json.RawMessage
	if !bind(w, r, &in) {
		return
	}
	if in == nil || len(in) != 0 {
		problem(w, 400, "invalid_request", "Run the local test without settings. Use the CLI to preview your own connections.")
		return
	}
	if !g.lab.replay.TryLock() {
		problem(w, 429, "busy", "Another Lab test is running. Try again in a moment.")
		return
	}
	defer g.lab.replay.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	report, err := isolatedRun(ctx)
	if err != nil {
		problem(w, 503, "local_test", "The local test could not finish. Check that temporary storage and loopback connections are available, then try again.")
		return
	}
	respond(w, report)
}

func (g *Gateway) wholeReport(w http.ResponseWriter, r *http.Request) {
	var in whole.Report
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		problem(w, 400, "invalid_report", "Choose a Whole tasks report in JSON format up to 512 KiB.")
		return
	}
	report, err := whole.Review(in)
	if err != nil {
		problem(w, 400, "invalid_report", err.Error())
		return
	}
	respond(w, report)
}

func serveTestPath(l net.Listener, h http.Handler) func() {
	// Only expose the one protocol used in the test. In particular the
	// temporary gateway's admin API is never reachable.
	mux := http.NewServeMux()
	mux.Handle("POST /v1/chat/completions", h)
	srv := &http.Server{Handler: mux, ReadTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 2 * time.Second, MaxHeaderBytes: 16384}
	go srv.Serve(l)
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			srv.Close()
		}
	}
}

// isolatedRun owns a fresh gateway and a separate scripted upstream. Nothing
// is copied from the serving gateway (including provider keys or the pin).
func isolatedRun(ctx context.Context) (whole.Report, error) {
	var empty whole.Report
	dir, err := os.MkdirTemp("", "llmr-whole-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(dir)
	mock, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return empty, err
	}
	defer mock.Close()
	script := whole.NewScript()
	stopMock := serveTestPath(mock, script)
	defer stopMock()
	direct := "http://" + mock.Addr().String() + "/v1"
	via, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return empty, err
	}
	defer via.Close()
	isolated, err := Open(dir, via.Addr().String())
	if err != nil {
		return empty, err
	}
	defer isolated.Close()
	model, err := (ModelInput{ID: "local-script", Kind: "custom", Model: "script", BaseURL: direct}).validate()
	if err != nil {
		return empty, err
	}
	// The synthetic endpoint belongs to this test. Its state is never saved
	// to a user's catalogue or used as evidence of provider verification.
	model.Verified = true
	isolated.store.cfg = settings{Profile: route.Profile{LocalOnly: true, Pinned: model.ID}, Models: []route.Model{model}}
	stopGateway := serveTestPath(via, isolated)
	defer stopGateway()
	return script.Demonstrate(ctx, isolated.base+"/v1", direct, isolated.store.key)
}
