package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/messages"
	"llmr.local/internal/responses"
	"llmr.local/pkg/route"
)

const messagesVersion = "2023-06-01"

func messageError(w http.ResponseWriter, status int, text string) {
	kind := "invalid_request_error"
	switch status {
	case 401:
		kind = "authentication_error"
	case 403:
		kind = "permission_error"
	case 429:
		kind = "rate_limit_error"
	default:
		if status >= 500 {
			kind = "api_error"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(object{"type": "error", "error": object{"type": kind, "message": text}})
}

func (g *Gateway) messages(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		messageError(w, 405, "Send a POST request.")
		return
	}
	var grant claudeGrant
	var launch string
	if r.URL.Path == "/admin/messages" {
		r.Header.Set("Anthropic-Version", messagesVersion)
	} else {
		key := bearer(r)
		if x := r.Header.Get("X-Api-Key"); x != "" {
			if r.Header.Get("Authorization") != "" {
				messageError(w, 401, "Use a single gateway credential.")
				return
			}
			key = x
		}
		if !matches(key, g.store.key) {
			var ok bool
			if grant, ok = g.claudeGrant(key); !ok {
				messageError(w, 401, "Check the app key or relaunch with llmr claude run.")
				return
			}
			launch = key
			if r.Header.Get("X-Claude-Code-Session-Id") == "" {
				r.Header.Set("X-Claude-Code-Session-Id", g.jobs.digest("launch-session", []byte(key)))
			}
		}
		if len(r.Header.Values("Anthropic-Version")) != 1 || !validName(r.Header.Get("Anthropic-Version"), 64) {
			messageError(w, 400, "Provide an anthropic-version header.")
			return
		}
	}
	switch r.URL.RawQuery {
	case "", "beta=true", "beta=false":
	default:
		messageError(w, 400, "Only the Messages beta query flag is supported.")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		messageError(w, 413, "Messages requests are limited to 4 MiB.")
		return
	}
	bound := grant.ID
	if id := g.jobs.identity(r); id != "" {
		g.jobs.mu.Lock()
		prior, e := g.jobs.load(id)
		g.jobs.mu.Unlock()
		if e != nil {
			messageError(w, 500, "Cannot read the session journal.")
			return
		}
		if prior != nil {
			if bound != "" && prior.Deployment != bound {
				messageError(w, 409, "This thread belongs to another model. Start a new Claude Code session.")
				return
			}
			bound = prior.Deployment
		}
	}
	sel, err := g.selectFor("", bound)
	if err != nil || sel.model.Protocol != "messages" || grant.ID != "" && grant.Revision != sel.model.Revision {
		messageError(w, 409, "Select a verified Messages connection and review the current local policy.")
		return
	}
	if launch != "" {
		sel.Reason = "Using the verified Claude Code connection for this session."
	}
	g.handleMessages(w, r, sel, raw, strings.HasSuffix(r.URL.Path, "/count_tokens"), false, launch)
}

type nativeBlock struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Tool    string          `json:"tool_use_id"`
	Content json.RawMessage `json:"content"`
}

func validateMessages(raw []byte, m route.Model, session, count bool) (bool, map[string]string, map[string]bool, error) {
	var in struct {
		Model    string
		Messages []struct {
			Role    string
			Content json.RawMessage
		}
		Tools []struct {
			Name string
			Type string
		}
		Stream    bool
		Limit     int             `json:"max_tokens"`
		MCP       json.RawMessage `json:"mcp_servers"`
		Container json.RawMessage `json:"container"`
		System    json.RawMessage `json:"system"`
	}
	fail := func(text string) (bool, map[string]string, map[string]bool, error) {
		return false, nil, nil, errors.New(text)
	}
	if !messages.ValidControls(raw) || json.Unmarshal(raw, &in) != nil || len(in.Messages) == 0 || in.Model != "auto" && in.Model != m.Model {
		return fail("Use auto or the selected model ID and include a nonempty messages array.")
	}
	if count && in.Stream || !count && (in.Limit < 1 || in.Limit > 1000000 || m.OutputLimit > 0 && in.Limit > m.OutputLimit) {
		return fail("Check max_tokens against the connection limit. Token counting requires a nonstreaming request.")
	}
	if in.MCP != nil || in.Container != nil {
		return fail("Remote MCP servers and hosted execution containers are outside this Messages profile.")
	}
	if len(in.System) > 0 && in.System[0] != '"' {
		var parts []nativeBlock
		if json.Unmarshal(in.System, &parts) != nil {
			return fail("Use a text system instruction.")
		}
		for _, p := range parts {
			if p.Type != "text" {
				return fail("Use text blocks in system instructions.")
			}
		}
	}
	tools := map[string]bool{}
	for _, t := range in.Tools {
		if t.Type != "" && t.Type != "custom" || !validName(t.Name, 256) || tools[t.Name] {
			return fail("Use uniquely named client tools. Hosted tools are outside this profile.")
		}
		tools[t.Name] = true
	}
	if len(tools) > 0 && !session && !count {
		return fail("Supply X-LLMR-Session for tools. Claude Code supplies its session ID automatically.")
	}
	calls := map[string]bool{}
	history := map[string]string{}
	for _, msg := range in.Messages {
		switch msg.Role {
		case "user", "assistant", "system":
		default:
			return fail("Check the Messages role.")
		}
		if len(msg.Content) > 0 && msg.Content[0] == '"' {
			continue
		}
		var blocks []nativeBlock
		if json.Unmarshal(msg.Content, &blocks) != nil || len(blocks) == 0 {
			return fail("Include text or an ordered array of Messages content blocks.")
		}
		for _, b := range blocks {
			switch b.Type {
			case "text", "thinking", "redacted_thinking", "tool_reference":
			case "tool_use":
				if msg.Role != "assistant" || !validName(b.ID, 256) || calls[b.ID] || !validName(b.Name, 256) {
					return fail("Each replayed assistant tool call needs its original unique ID and name.")
				}
				calls[b.ID] = true
			case "tool_result":
				if msg.Role != "user" || !calls[b.Tool] || history[b.Tool] != "" || len(b.Content) == 0 || string(b.Content) == "null" {
					return fail("Replay each tool call followed by one matching user tool result.")
				}
				history[b.Tool] = "tool_use"
				if b.Content[0] != '"' {
					var parts []nativeBlock
					if json.Unmarshal(b.Content, &parts) != nil {
						return fail("Tool results must contain text or a block array.")
					}
					for _, part := range parts {
						if part.Type != "text" && part.Type != "tool_reference" {
							return fail("Only text and tool references are supported in tool results.")
						}
					}
				}
			default:
				return fail("Use text and client tool blocks. Media and hosted extensions are outside this Messages profile.")
			}
		}
	}
	if len(calls) != len(history) || len(calls) > 0 && !session && !count {
		return fail("Replay the full tool exchange with a stable session ID.")
	}
	return in.Stream, history, tools, nil
}

func (g *Gateway) handleMessages(w http.ResponseWriter, r *http.Request, sel selection, raw []byte, count, preview bool, launch string) {
	id := g.jobs.identity(r)
	stream, history, tools, err := validateMessages(raw, sel.model, id != "", count)
	rec := newReceipt(sel, stream)
	w.Header().Set("X-LLMR-Decision-ID", rec.ID)
	reject := func(status int, text string) {
		if !preview {
			rec.Status = "blocked"
			rec.Detail = text
			g.record(rec)
		}
		messageError(w, status, text)
	}
	if err != nil {
		reject(400, err.Error())
		return
	}
	if expected := r.Header.Get("X-LLMR-Expected-Model"); expected != "" && expected != sel.ID {
		reject(409, "The selected deployment changed. Preview the route again.")
		return
	}
	if !preview {
		select {
		case g.inflight <- struct{}{}:
			defer func() { <-g.inflight }()
		default:
			reject(429, "The gateway is busy. Wait for a request to finish.")
			return
		}
	}
	if launch != "" {
		grant, ok := g.claudeGrant(launch)
		if !ok || grant.ID != sel.ID || grant.Revision != sel.model.Revision {
			reject(401, "The Claude Code connection changed. Relaunch the client.")
			return
		}
	}
	if count {
		if err := g.quotas.check(sel.ID, sel.model.Revision, 0, 1, true); err != nil {
			reject(429, err.Error())
			return
		}
		rec.Scope = "count"
		g.countMessage(w, r, sel, raw, &rec)
		return
	}
	// Canonicalize the outer JSON so whitespace changes do not reissue a job.
	var body json.RawMessage
	body, _ = json.Marshal(json.RawMessage(raw))
	v, denied := g.admit(r, sel, body, &rec, history, preview)
	if denied != nil {
		reject(denied.status, denied.detail)
		return
	}
	if preview {
		respond(w, sel.Decision)
		return
	}
	ctx, cancel := v.context(r.Context(), sel, 2*time.Minute)
	defer cancel()
	rec.Attempts = 1
	result := messages.Forward(ctx, w, body, sel.target, r.Header, r.URL.RawQuery, false, func(c responses.Call) error {
		if !tools[c.Name] {
			return errors.New("undeclared tool")
		}
		return v.before(c)
	})
	rec.finish(result.Result, sel.model)
	v.settle(&rec)
	g.record(rec)
}

func (g *Gateway) countMessage(w http.ResponseWriter, r *http.Request, sel selection, body []byte, rec *Receipt) bool {
	ctx, cancel := sel.context(r.Context(), 30*time.Second)
	defer cancel()
	rec.Attempts = 1
	diagnostic := diagnose(&sel)
	res := messages.Forward(ctx, w, body, sel.target, r.Header, r.URL.RawQuery, true, nil)
	rec.finish(res.Result, sel.model)
	if diagnostic.detail != "" {
		rec.Detail = diagnostic.detail
	}
	// Count metadata describes a future input. No generation has been purchased.
	rec.Cost = nil
	g.record(*rec)
	return res.Completed && res.UsageKnown && res.Input > 0
}
