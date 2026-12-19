package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"llmr.local/internal/collab"
	"llmr.local/internal/messages"
	"llmr.local/internal/relay"
	"llmr.local/internal/responses"
	"llmr.local/internal/strictjson"
	"llmr.local/pkg/route"
)

type chatTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
type workspaceRequest struct {
	ID, Revision string
	Messages     []chatTurn
}

func parseConversation(w http.ResponseWriter, r *http.Request) (workspaceRequest, error) {
	var in workspaceRequest
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 420<<10))
	if err != nil || strictjson.Decode(data, &in) != nil || len(in.Messages) == 0 || len(in.Messages) > 64 || len(in.Messages)%2 == 0 {
		return in, errors.New("Send a text conversation ending with your message. Start a new chat after 32 turns.")
	}
	total := 0
	for i, m := range in.Messages {
		total += len(m.Content)
		if strings.TrimSpace(m.Content) == "" || (i%2 == 0 && m.Role != "user") || (i%2 == 1 && m.Role != "assistant") {
			return in, errors.New("Expected alternating user and assistant text.")
		}
	}
	if total > 64<<10 {
		return in, errors.New("Conversation exceeds 64 KiB. Start a new chat.")
	}
	return in, nil
}

// Resolve a per-turn selection under the same local-only epoch as normal
// gateway routing. Never change the global pin, create a tool session or use
// a fallback. The revision ties user consent to the chosen account.
func (g *Gateway) conversationTarget(r *http.Request, in workspaceRequest) (selection, *account, error) {
	s := g.store
	if !strings.HasPrefix(in.ID, "ws_") {
		sel, err := g.selectFor("", in.ID)
		if err != nil {
			return selection{}, nil, err
		}
		if sel.ID != in.ID || sel.model.Revision != in.Revision {
			return selection{}, nil, changedAccount
		}
		return sel, nil, nil
	}
	s.mu.RLock()
	var picked workspaceItem
	for _, v := range s.workspaceItems() {
		if v.ID == in.ID {
			picked = v
			break
		}
	}
	s.mu.RUnlock()
	if picked.ID == "" || picked.Revision != in.Revision || picked.Status == "unavailable" {
		return selection{}, nil, changedAccount
	}
	if picked.Status == "blocked" {
		if picked.Health != nil && picked.Health.State == "limited" {
			return selection{}, nil, errRateWait
		}
		return selection{}, nil, errors.New(picked.Detail)
	}
	if picked.Provider == "chatgpt" {
		if !g.session(r) || r.Header.Get("Origin") != g.base {
			return selection{}, nil, errors.New("ChatGPT plan access is available only inside LLMR Chat.")
		}
		if err := g.ensurePlanToken(r.Context()); err != nil {
			return selection{}, nil, err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := s.space.Accounts[picked.Provider]
	if a == nil || a.Revision != in.Revision {
		return selection{}, nil, changedAccount
	}
	index := slices.IndexFunc(a.Catalog, func(e entry) bool { return !e.Missing && e.Unsupported == "" && a.id(e) == in.ID })
	if index < 0 {
		return selection{}, nil, changedAccount
	}
	e := a.Catalog[index]
	if e.Evidence != nil && e.Evidence.RetryAt.After(time.Now()) {
		return selection{}, nil, errRateWait
	}
	spec := providers[a.Provider]
	m := route.Model{ID: in.ID, Revision: in.Revision, Kind: a.Provider, BaseURL: spec.base, Model: picked.Model, Label: picked.Label, Protocol: picked.Protocol, Local: spec.local, HasKey: a.credential.Key != ""}
	m.OutputLimit = e.OutputLimit
	sel := selection{model: m, Decision: route.Decision{ID: in.ID, Label: m.Label, Model: m.Model, Destination: picked.Destination, Local: m.Local, Reason: "Selected for this conversation."}}
	client := g.local
	if !m.Local {
		if s.cfg.LocalOnly {
			return selection{}, nil, route.ErrLocal
		}
		if !m.HasKey {
			return selection{}, nil, route.ErrKey
		}
		sel.epoch = g.hostedCtx
		client = g.hosted
	}
	if m.BaseURL == g.base+"/v1" {
		return selection{}, nil, errors.New("Select a separate local runtime.")
	}
	observed := *client
	observed.Transport = observer{base: client.Transport, gateway: g, id: m.ID, rev: m.Revision}
	sel.target = relay.Target{BaseURL: m.BaseURL, Model: m.Model, Key: a.credential.Key, Client: &observed}
	return sel, a, nil
}

type diagnosticTransport struct {
	base   http.RoundTripper
	detail string
	plan   bool
	code   string
}

func (d *diagnosticTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := d.base.RoundTrip(r)
	if err != nil {
		return res, err
	}
	if d.plan {
		d.code, d.detail = preparePlanResponse(res)
	} else if res.StatusCode >= 300 {
		d.code, d.detail = providerFailure(res.StatusCode, res.Body)
	}
	return res, err
}
func diagnose(sel *selection) *diagnosticTransport {
	client := *sel.target.Client
	d := &diagnosticTransport{base: client.Transport, plan: sel.model.Kind == "chatgpt"}
	client.Transport = d
	sel.target.Client = &client
	return d
}

type conversationSink struct {
	sink
	body bytes.Buffer
}

func (w *conversationSink) Write(b []byte) (int, error) { return w.body.Write(b) }

type textBlock struct{ Type, Text string }

func blocksText(content []textBlock, kind string) string {
	var out strings.Builder
	for _, b := range content {
		if b.Type == kind {
			out.WriteString(b.Text)
		}
	}
	return out.String()
}
func responseText(items []json.RawMessage) string {
	var out strings.Builder
	for _, raw := range items {
		var item struct {
			Type, Role string
			Content    []textBlock
		}
		if json.Unmarshal(raw, &item) == nil && item.Type == "message" && item.Role == "assistant" {
			out.WriteString(blocksText(item.Content, "output_text"))
		}
	}
	return out.String()
}

// Some streams send all visible text in deltas and finish with an empty
// output array. Prefer the final snapshot if present. Never display partial
// text, reasoning deltas, or text from an unsuccessful stream.
type conversationStream struct {
	sink
	deltas   strings.Builder
	overflow bool
	reply    string
}

func (s *conversationStream) Write(frame []byte) (int, error) {
	var event struct {
		Type     string
		Delta    json.RawMessage
		Response struct{ Output []json.RawMessage }
	}
	if json.Unmarshal(responseFrameData(frame), &event) == nil {
		switch event.Type {
		case "response.output_text.delta":
			var part string
			if !s.overflow && json.Unmarshal(event.Delta, &part) == nil {
				if s.deltas.Len()+len(part) > 1<<20 {
					s.overflow = true
					s.deltas.Reset()
				} else {
					s.deltas.WriteString(part)
				}
			}
		case "response.completed":
			s.reply = responseText(event.Response.Output)
			if len(event.Response.Output) == 0 && !s.overflow {
				s.reply = s.deltas.String()
			}
		}
	}
	return len(frame), nil
}

func conversationBody(m route.Model, turns []chatTurn) []byte {
	return teamBody(m, turns, nil)
}

// Only reviewed team steps can add image blocks. No external URL is fetched.
func teamBody(m route.Model, turns []chatTurn, pictures []collab.Picture) []byte {
	limit := 2048
	if m.OutputLimit > 0 {
		limit = min(m.OutputLimit, limit)
	}
	data := object{"model": "auto", "messages": turns, "max_tokens": limit}
	if m.Protocol == "responses" {
		data = object{"model": "auto", "input": turns, "stream": true, "store": false, "max_output_tokens": limit}
		// ChatGPT plan usage accepts a subset of the public Responses API.
		// Its plan and app limits apply, rather than an API token reservation.
		if m.Kind == "chatgpt" {
			delete(data, "max_output_tokens")
		}
	}
	if m.Kind == "openai" && m.Protocol == "chat" && strings.HasPrefix(m.Model, "o") {
		delete(data, "max_tokens")
		data["max_completion_tokens"] = limit
	}
	if len(pictures) > 0 {
		field, kind := "messages", "text"
		if m.Protocol == "responses" {
			field, kind = "input", "input_text"
		}
		parts := []object{{"type": kind, "text": turns[0].Content}}
		for _, image := range pictures {
			url := "data:image/png;base64," + image.PNG
			switch m.Protocol {
			case "messages":
				parts = append(parts, object{"type": "image", "source": object{"type": "base64", "media_type": "image/png", "data": image.PNG}})
			case "responses":
				parts = append(parts, object{"type": "input_image", "image_url": url})
			default:
				parts = append(parts, object{"type": "image_url", "image_url": object{"url": url}})
			}
		}
		data[field] = []object{{"role": "user", "content": parts}}
	}
	raw, _ := json.Marshal(data)
	return raw
}

func runConversation(ctx context.Context, sel selection, body []byte, id string) (relay.Result, string, string) {
	dest := &conversationSink{sink: sink{http.Header{}}}
	noTools := func(responses.Call) error { return errors.New("Chat is text only.") }
	if sel.model.Protocol == "responses" {
		stream := &conversationStream{sink: sink{http.Header{}}}
		result := responses.Forward(ctx, stream, body, sel.target, noTools)
		return result.Result, stream.reply, result.FailureCode
	}
	if sel.model.Protocol == "messages" {
		headers := http.Header{}
		headers.Set("anthropic-version", messagesVersion)
		result := messages.Forward(ctx, dest, body, sel.target, headers, "", false, noTools)
		var payload struct{ Content []textBlock }
		_ = json.Unmarshal(dest.body.Bytes(), &payload)
		return result.Result, blocksText(payload.Content, "text"), ""
	}
	var result relay.Result
	if sel.Demo {
		result = demo(ctx, dest, id, false, true)
	} else {
		result = relay.Forward(ctx, dest, body, sel.target)
	}
	var payload struct {
		Choices []struct{ Message struct{ Content string } }
	}
	if json.Unmarshal(dest.body.Bytes(), &payload) != nil || len(payload.Choices) != 1 {
		return result, "", ""
	}
	return result, payload.Choices[0].Message.Content, ""
}

func (g *Gateway) workspaceSend(w http.ResponseWriter, r *http.Request) {
	in, err := parseConversation(w, r)
	if err != nil {
		wsFail(w, err)
		return
	}
	g.runWorkspaceRequest(w, r, in, false)
}

func (g *Gateway) runWorkspaceRequest(w http.ResponseWriter, r *http.Request, in workspaceRequest, check bool) {
	sel, a, err := g.conversationTarget(r, in)
	if errors.Is(err, errRateWait) {
		problem(w, 429, "quota_exhausted", err.Error())
		return
	}
	if err != nil {
		wsFail(w, err)
		return
	}
	sel.Reason = "Selected in LLMR Chat."
	if check {
		sel.Reason = "User-confirmed reply check in LLMR Chat."
		if sel.model.OutputLimit == 0 || sel.model.OutputLimit > 128 {
			sel.model.OutputLimit = 128
		}
	}
	out, failure := g.sendConversation(r, sel, a, in.Messages, check)
	if out.id != "" {
		w.Header().Set("X-LLMR-Decision-ID", out.id)
	}
	if out.healthUnsaved {
		w.Header().Set("X-LLMR-Health", "unsaved")
	}
	if failure != nil {
		problem(w, failure.status, failure.code, failure.detail)
		return
	}
	if check {
		respond(w, object{"ok": true, "latency_ms": out.elapsed})
		return
	}
	respond(w, object{"text": out.text, "model": sel.Model})
}

type conversationResult struct {
	id, text      string
	elapsed       float64
	healthUnsaved bool
}

// Manual Chat, connection checks and approved coding steps all use the same
// admission, cancellation, quota, accounting and reply validation path.
func (g *Gateway) sendConversation(r *http.Request, sel selection, a *account, turns []chatTurn, check bool) (conversationResult, *denial) {
	return g.sendTeamConversation(r, sel, a, turns, check, nil)
}

func (g *Gateway) sendTeamConversation(r *http.Request, sel selection, a *account, turns []chatTurn, check bool, pictures []collab.Picture) (conversationResult, *denial) {
	var out conversationResult
	select {
	case g.inflight <- struct{}{}:
		defer func() { <-g.inflight }()
	default:
		return out, &denial{429, "busy", "Wait for another request to finish."}
	}
	body := teamBody(sel.model, turns, pictures)
	rec := newReceipt(sel, sel.model.Protocol == "responses")
	request := r.Clone(r.Context())
	request.Header = http.Header{}
	v, d := g.admit(request, sel, body, &rec, nil, false)
	if d != nil {
		return out, d
	}
	rec.Scope = "workspace"
	if check {
		rec.Scope = "reply_check"
	}
	out.id = rec.ID
	ctx, cancel := v.context(r.Context(), sel, 2*time.Minute)
	defer cancel()
	if a != nil {
		stop := context.AfterFunc(a.ctx, cancel)
		defer stop()
		if a.ctx.Err() != nil {
			cancel()
		}
	}
	diagnostic := diagnose(&sel)
	if !sel.Demo {
		rec.Attempts = 1
	}
	result, reply, code := runConversation(ctx, sel, body, rec.ID)
	rec.finish(result, sel.model)
	if diagnostic.code != "" {
		code = diagnostic.code
	}
	switch {
	case !result.Completed && diagnostic.plan:
		rec.Detail = planFailure(code, result.Reason, diagnostic.detail, rec.Detail)
	case diagnostic.detail != "":
		rec.Detail = diagnostic.detail
	case !result.Completed:
		code, rec.Detail = workspaceFailure(code, result.Reason, rec.Detail)
	case result.Completed && (strings.TrimSpace(reply) == "" || (result.Finish != "stop" && result.Finish != "end_turn")):
		code = "empty_reply"
		rec.Status = "failed"
		rec.Detail = "No complete text reply. Try a shorter task or select a different text model."
	case result.Completed && sel.target.Key != "" && strings.Contains(reply, sel.target.Key):
		code = "reply_format"
		rec.Status = "failed"
		rec.Detail = "The provider echoed a credential. Its response was discarded."
	}
	if check {
		rec.Detail = strings.ReplaceAll(rec.Detail, "Your draft is still here.", "No chat history was sent.")
	}
	v.settle(&rec)
	g.record(rec)
	if a != nil && ctx.Err() != context.Canceled && result.Reason != "client_disconnected" {
		until := g.quotas.blockedUntil(sel.ID, a.Revision)
		action := recoveryAction(code, result.Reason)
		if diagnostic.plan && code == "insufficient_quota" {
			action = "usage"
		}
		if err := g.recordReplyEvidence(a, sel.ID, rec, action, until); err != nil {
			// A completed request must never be presented as safe to replay
			// merely because a local write failed.
			out.healthUnsaved = true
		}
	}
	out.elapsed = rec.TotalMS
	if rec.Status != "completed" {
		if code == "" {
			code = "provider_error"
		}
		return out, &denial{502, code, rec.Detail}
	}
	out.text = reply
	return out, nil
}
