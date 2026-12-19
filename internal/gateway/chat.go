package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/relay"
	"llmr.local/internal/responses"
	"llmr.local/pkg/route"
)

type selection struct {
	route.Decision
	pilot  *PilotProfile
	model  route.Model
	target relay.Target
	epoch  context.Context
}

func (g *Gateway) selectRoute(verifyID string) (selection, error) {
	return g.selectFor(verifyID, "")
}
func (g *Gateway) selectFor(verifyID, bound string) (selection, error) {
	s := g.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	cfg := s.snapshot()
	if bound != "" {
		cfg.Pinned = bound
	}
	d, err := route.Plan(cfg.Profile, cfg.Models, verifyID)
	sel := selection{Decision: d}
	if err != nil {
		return sel, err
	}
	for _, m := range cfg.Models {
		if m.ID != d.ID {
			continue
		}
		if bound != "" {
			sel.Reason = "Continuing this session on its original deployment."
		}
		sel.model = m
		client := g.local
		if !m.Local {
			client = g.hosted
			sel.epoch = g.hostedCtx
		}
		observed := *client
		observed.Transport = observer{base: client.Transport, gateway: g, id: m.ID, rev: m.Revision}
		sel.target = relay.Target{BaseURL: m.BaseURL, Model: m.Model, Key: s.secret(m), Client: &observed}
		if !d.Demo && strings.EqualFold(m.BaseURL, g.base+"/v1") {
			return sel, errors.New("The gateway cannot forward to itself. Enter the provider URL.")
		}
		return sel, nil
	}
	return sel, route.ErrAbsent
}

func (s selection) context(parent context.Context, timeout time.Duration) (context.Context, func()) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	if s.epoch == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(s.epoch, cancel)
	if s.epoch.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

type input struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Messages []struct {
		Role    string
		Content json.RawMessage
	} `json:"messages"`
	Tools     []json.RawMessage `json:"tools"`
	Functions []json.RawMessage `json:"functions"`
	Format    json.RawMessage   `json:"response_format"`
	N         *int              `json:"n"`
	Options   struct {
		Usage bool `json:"include_usage"`
	} `json:"stream_options"`
}

func (in input) check(sel selection) error {
	if in.Model != "auto" {
		return errors.New("Use the model alias auto. Choose its destination in Models.")
	}
	if len(in.Messages) == 0 || in.N != nil && (*in.N < 1 || *in.N > 128) {
		return errors.New("Include a nonempty messages array and a valid choice count.")
	}
	if sel.Demo && (len(in.Tools) > 0 || len(in.Functions) > 0 || len(in.Format) > 0 || in.N != nil && *in.N != 1) {
		return errors.New("The simulated demo supports one plain text choice. Pin a compatible model for this request.")
	}
	for _, m := range in.Messages {
		if m.Role == "" {
			return errors.New("Each message needs a role.")
		}
		if (sel.Local || sel.model.BudgetUSD > 0) && len(m.Content) > 0 && m.Content[0] == '[' {
			var parts []struct{ Type string }
			if json.Unmarshal(m.Content, &parts) != nil {
				return errors.New("Invalid message parts.")
			}
			for _, part := range parts {
				if part.Type != "text" {
					return errors.New("Only text parts are accepted on local or budgeted routes. Remove remote media and attachments.")
				}
			}
		}
	}
	return nil
}

func (g *Gateway) chat(w http.ResponseWriter, r *http.Request) {
	const maxBody = 4 << 20
	// Avoid repeated growth and copying for large known-length SDK requests.
	// Bound reads independently of the length the client supplied.
	var buf bytes.Buffer
	if r.ContentLength >= 32<<10 && r.ContentLength <= maxBody {
		buf.Grow(int(r.ContentLength) + bytes.MinRead)
	}
	_, err := buf.ReadFrom(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		problem(w, 413, "too_large", "Requests are limited to 4 MiB.")
		return
	}
	raw := buf.Bytes()
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		problem(w, 400, "invalid_request", "Send a JSON object.")
		return
	}
	preview := r.URL.Path == "/admin/preview" || r.URL.Path == "/llmr/v1/plan"
	native := strings.HasSuffix(r.URL.Path, "/responses") || preview && fields["input"] != nil
	protocol := "chat"
	if native {
		protocol = "responses"
	}
	var bound string
	if id := g.jobs.identity(r); id != "" {
		g.jobs.mu.Lock()
		prev, e := g.jobs.load(id)
		g.jobs.mu.Unlock()
		if e != nil {
			problem(w, 500, "storage", e.Error())
			return
		}
		if prev != nil {
			bound = prev.Deployment
		}
	}
	sel, err := g.selectFor("", bound)
	if preview && !native && err == nil && sel.model.Protocol == "messages" {
		g.handleMessages(w, r, sel, raw, false, true, "")
		return
	}
	if err == nil && bound == "" && !native {
		sel = g.choosePilot(r, fields, sel)
	}
	sample := r.URL.Path == "/admin/tests/sample"
	if sample && (sel.pilot == nil || sel.pilot.Mode != "shadow" || sel.pilot.Version != r.Header.Get("X-LLMR-Profile-Version")) {
		problem(w, 409, "shadow_unavailable", "This request is no longer eligible for shadow mode.")
		return
	}
	var stream bool
	if v := fields["stream"]; v != nil && json.Unmarshal(v, &stream) != nil {
		problem(w, 400, "invalid_request", "Use a boolean for stream.")
		return
	}
	rec := newReceipt(sel, stream)
	rec.Experiment, rec.Workload, rec.Shadow = sel.Experiment, sel.Workload, sel.Shadow
	rec.PilotPercent = sel.PilotPercent
	rec.PilotCandidate = sel.pilot != nil && sel.ID == sel.pilot.Candidate
	if id := g.jobs.identity(r); id != "" {
		rec.Session = id
		rec.Scope = "session"
	}
	rec.Protocol = protocol
	w.Header().Set("X-LLMR-Decision-ID", rec.ID)
	reject := func(d *denial) {
		if !preview {
			rec.Status = "blocked"
			rec.Detail = d.detail
			g.record(rec)
		}
		problem(w, d.status, d.code, d.detail)
	}
	if version := r.Header.Get("X-LLMR-Profile-Version"); version != "" && (sel.pilot == nil || version != sel.pilot.Version) {
		err = errors.New("The invoice profile changed. Preview the invoice again.")
	}
	if expected := r.Header.Get("X-LLMR-Expected-Percent"); expected != "" && (sel.pilot == nil || expected != fmt.Sprint(sel.PilotPercent)) {
		err = errors.New("The invoice stage changed. Preview the invoice again.")
	}
	if expected := r.Header.Get("X-LLMR-Expected-Model"); expected != "" && expected != sel.ID {
		err = errors.New("The active model changed. Review the destination and try again.")
	}
	if err == nil && protocol != sel.model.Protocol {
		err = fmt.Errorf("The selected model uses %s. Pin a verified %s connection for this endpoint.", sel.model.Protocol, protocol)
	}
	var in input
	var history map[string]string
	if err == nil {
		if native {
			history, err = checkResponses(fields, sel.model, g.jobs.identity(r) != "")
		} else if json.Unmarshal(raw, &in) != nil {
			err = errors.New("Check the Chat Completions JSON body.")
		} else {
			err = in.check(sel)
		}
	}
	if err == nil {
		err = limitGeneration(fields, sel.model)
	}
	if err != nil {
		status := 400
		if preview || bound != "" {
			status = 409
		}
		reject(&denial{status, "route_blocked", err.Error()})
		return
	}
	body, _ := json.Marshal(fields)
	if !preview {
		select {
		case g.inflight <- struct{}{}:
			defer func() { <-g.inflight }()
		default:
			reject(&denial{429, "busy", "The gateway is busy. Wait for a request to finish."})
			return
		}
	}
	v, deny := g.admitSelected(r, sel, body, &rec, history, preview)
	if deny != nil {
		reject(deny)
		return
	}
	if preview {
		respond(w, sel.Decision)
		return
	}
	if rec.PilotCandidate && rec.TaggedTask {
		// The sample is fixed at completion, after response headers are sent.
		// This tells the app which replies to hand to its independent checker.
		w.Header().Set("X-LLMR-Review", "challenger")
	}
	limit := 2 * time.Minute
	if sel.model.DeadlineSeconds != 0 {
		limit = time.Duration(sel.model.DeadlineSeconds) * time.Second
	}
	if sel.pilot != nil {
		limit = min(limit, time.Duration(sel.pilot.Total)*time.Millisecond-time.Since(rec.At))
	}
	ctx, cancel := v.context(r.Context(), sel, limit)
	defer cancel()
	var result relay.Result
	var audit *gradeSink
	if sel.pilot != nil {
		audit = &gradeSink{}
		w = auditWriter{w, audit}
	}
	beforeSend := time.Since(rec.At)
	if sel.Demo {
		w.Header().Set("X-LLMR-Simulated", "true")
		result = demo(ctx, w, rec.ID, stream, in.Options.Usage)
	} else {
		rec.Attempts = 1
		if native {
			result = responses.Forward(ctx, w, body, sel.target, v.before).Result
		} else {
			result = relay.ForwardFields(ctx, w, fields, sel.target)
		}
		if result.Reason == "client_disconnected" && r.Context().Err() == nil && ctx.Err() == context.Canceled {
			if result.Status == 499 {
				problem(w, 409, "policy_changed", "Hosted access was revoked. The request was canceled.")
			} else if stream {
				if native {
					io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"code\":\"policy_changed\",\"message\":\"Hosted access was revoked.\"}\n\n")
				} else {
					io.WriteString(w, "data: {\"error\":{\"code\":\"policy_changed\",\"message\":\"Hosted access was revoked.\"}}\n\n")
				}
			}
		}
	}
	if sel.pilot != nil && result.FirstMS > 0 {
		result.FirstMS += float64(beforeSend.Nanoseconds()) / 1e6
	}
	rec.finish(result, sel.model)
	v.settle(&rec)
	if sel.pilot != nil {
		g.observePilot(sel, rec, audit, sample, len(body)+len(sel.Model)+1024, result.Finish)
	} else {
		g.record(rec)
	}
}

func newReceipt(sel selection, stream bool) Receipt {
	// Names and origins can be shared by multiple connections. Bind setup
	// evidence to the exact model configuration that served this request.
	return Receipt{
		Protocol: sel.model.Protocol, Scope: "request", ID: token("dec_")[:20], At: time.Now().UTC(),
		ModelID: sel.model.ID, ModelRevision: sel.model.Revision, Label: sel.Label, Model: sel.Model,
		Destination: sel.Destination, Local: sel.Local, Demo: sel.Demo, Reason: sel.Reason, Stream: stream,
	}
}

func (g *Gateway) record(r Receipt) {
	if err := g.store.record(r); err != nil {
		log.Print("LLMR could not store the decision receipt. Check local storage.")
	}
}

func (r *Receipt) finish(result relay.Result, m route.Model) {
	r.FirstMS = result.FirstMS
	r.TotalMS = max(result.FirstMS, float64(time.Since(r.At).Microseconds())/1000)
	r.Known = result.UsageKnown
	r.Input, r.Output = result.Input, result.Output
	if m.Kind == "demo" {
		zero := 0.0
		r.Cost = &zero
	} else if r.Known && m.InputRate != nil && m.OutputRate != nil {
		estimate := (float64(r.Input)*(*m.InputRate) + float64(r.Output)*(*m.OutputRate)) / 1e6
		r.Cost = &estimate
	}
	if result.Completed {
		r.Status = "completed"
		return
	}
	r.Status = "failed"
	switch result.Reason {
	case "client_disconnected", "upstream_stream_interrupted", "deadline_exceeded":
		r.Status = "interrupted"
		r.Detail = "The stream was canceled or ended early. Usage may be incomplete."
	case "tool_call_blocked":
		r.Status = "interrupted"
		r.Detail = "Action status unknown. LLMR blocked an unsafe or repeated tool call. Inspect the session before continuing."
	case "upstream_http_error":
		r.Detail = fmt.Sprintf("Provider returned HTTP %d. Check the model ID, credentials and quota.", result.Status)
	case "upstream_unreachable":
		r.Detail = "Cannot reach the endpoint. Check the address and that the model server is running."
	default:
		r.Detail = "The endpoint did not return a valid Chat Completions reply."
		if m.Protocol == "responses" {
			r.Detail = "Expected a complete native Responses reply. Check HTTP streaming and tool support."
		}
		if m.Protocol == "messages" {
			r.Detail = "Expected a complete native Messages reply. Check token counting, streaming and tool support."
		}
	}
}

const VerifyMessage = "Reply with just the word ready."

type sink struct{ h http.Header }

func (s sink) Header() http.Header         { return s.h }
func (s sink) Write(b []byte) (int, error) { return len(b), nil }
func (s sink) WriteHeader(int)             {}
func (s sink) Flush()                      {}

func (g *Gateway) verify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID       string   `json:"id"`
		Revision string   `json:"revision"`
		Cap      *float64 `json:"cap_usd"`
	}
	if !bind(w, r, &in) {
		return
	}
	if in.ID == "" || in.ID == "demo" {
		problem(w, 400, "invalid_model", "Select a real connection to verify.")
		return
	}
	sel, err := g.selectRoute(in.ID)
	if err != nil {
		problem(w, 409, "route_blocked", err.Error())
		return
	}
	if in.Cap != nil || in.Revision != "" {
		ceiling, e := ProbeCeiling(sel.model)
		if e != nil || in.Cap == nil || *in.Cap < ceiling || in.Revision == "" || in.Revision != sel.model.Revision {
			problem(w, 409, "approval_changed", "Review the current connection revision and estimated cost before running conformance checks.")
			return
		}
	}
	if !g.probe(w, r, sel) {
		return
	}
	// Avoid approving a connection that was edited during the probe.
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	for i, m := range cfg.Models {
		if m.ID != in.ID {
			continue
		}
		if m != sel.model || s.secret(m) != sel.target.Key || cfg.LocalOnly && !m.Local {
			break
		}
		cfg.Models[i].Verified = true
		if err := s.save(cfg); err != nil {
			problem(w, 500, "storage", err.Error())
			return
		}
		respond(w, object{"ok": true})
		return
	}
	problem(w, 409, "model_changed", "The connection changed during verification. Test it again.")
}
