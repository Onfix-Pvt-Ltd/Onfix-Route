package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/relay"
	"llmr.local/internal/responses"
)

func (g *Gateway) codexAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !bind(w, r, &req) {
		return
	}
	action := r.PathValue("action")
	switch action {
	case "disconnect":
		if err := g.profile.Remove(); err != nil {
			problem(w, 409, "profile_conflict", err.Error())
			return
		}
	case "connect", "check":
		sel, err := g.selectRoute("")
		if err != nil || sel.model.Protocol != "responses" || action == "connect" && req.ID != sel.ID || req.ID != "" && req.ID != sel.ID {
			problem(w, 409, "not_ready", "Verify and pin a Responses connection, then review the selected destination.")
			return
		}
		if action == "connect" {
			s := g.profile.Status(true)
			if !s.Installed || s.Conflict || s.Connected && !s.Current {
				problem(w, 409, "profile_conflict", s.Message)
				return
			}
		}
		if !g.probe(w, r, sel) {
			return
		}
		g.store.mu.RLock()
		defer g.store.mu.RUnlock()
		cfg := g.store.snapshot()
		found := false
		for _, m := range cfg.Models {
			if m.ID == cfg.Pinned && m == sel.model && (!cfg.LocalOnly || m.Local) && g.store.secret(m) == sel.target.Key {
				found = true
			}
		}
		if !found {
			problem(w, 409, "model_changed", "The connection changed during the check. Review the pin and try again.")
			return
		}
		if action == "connect" {
			if err := g.profile.Install(); err != nil {
				problem(w, 409, "profile_conflict", err.Error())
				return
			}
		}
	default:
		http.NotFound(w, r)
		return
	}
	respond(w, object{"ok": true})
}

// The relay writes complete frames. Retain only the bounded terminal output,
// in memory, long enough to replay it in the second synthetic turn.
type probeSink struct {
	sink
	output []json.RawMessage
}

func responseFrameData(frame []byte) []byte {
	raw := bytes.Buffer{}
	for _, line := range bytes.FieldsFunc(frame, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if b, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			raw.Write(b)
			raw.WriteByte('\n')
		}
	}
	return raw.Bytes()
}

func (p *probeSink) Write(frame []byte) (int, error) {
	var event struct {
		Type     string
		Response struct{ Output []json.RawMessage }
	}
	if json.Unmarshal(responseFrameData(frame), &event) == nil && event.Type == "response.completed" {
		p.output = event.Response.Output
	}
	return len(frame), nil
}

func checkOutput(output []json.RawMessage, turn int) (string, bool) {
	var result string
	for _, raw := range output {
		var it struct {
			Type, Name, Arguments, Role string
			Call                        string `json:"call_id"`
			Content                     []struct{ Type, Text string }
		}
		if json.Unmarshal(raw, &it) != nil {
			return "", false
		}
		if it.Type == "reasoning" {
			continue
		}
		if turn == 0 {
			var args map[string]any
			if it.Type != "function_call" || it.Name != "llmr_check" || it.Call == "" || result != "" || json.Unmarshal([]byte(it.Arguments), &args) != nil || args == nil || len(args) != 0 {
				return "", false
			}
			result = it.Call
		} else {
			if it.Type != "message" || it.Role != "assistant" {
				return "", false
			}
			for _, part := range it.Content {
				if part.Type != "output_text" {
					return "", false
				}
				result += part.Text
			}
		}
	}
	return result, result != "" && (turn == 0 || strings.TrimSpace(result) == "ready")
}

func (g *Gateway) probe(w http.ResponseWriter, r *http.Request, sel selection) bool {
	select {
	case g.inflight <- struct{}{}:
		defer func() { <-g.inflight }()
	default:
		problem(w, 429, "busy", "Wait for an active request to finish.")
		return false
	}
	ctx, cancel := sel.context(r.Context(), 60*time.Second)
	defer cancel()
	req := r.Clone(ctx)
	req.Header = http.Header{}
	if sel.model.Protocol == "messages" {
		return g.probeMessages(w, req, sel)
	}
	diagnostic := diagnose(&sel)
	turns := 1
	native := sel.model.Protocol == "responses"
	if native {
		turns = 2
		req.Header.Set("X-LLMR-Session", token("probe_"))
		defer g.jobs.finishProbe(g.jobs.identity(req))
	}
	user := object{"role": "user", "content": "First call llmr_check with no arguments. After receiving the result, reply with just the word ready."}
	history := map[string]string{}
	input := []any{user}
	for turn := 0; turn < turns; turn++ {
		limit := 32
		if native {
			limit = 128
		}
		if sel.model.OutputLimit > 0 {
			limit = min(limit, sel.model.OutputLimit)
		}
		data := object{"model": "auto", "stream": true}
		if native {
			data["input"] = input
			data["store"] = false
			data["max_output_tokens"] = limit
			if turn == 0 {
				data["tool_choice"] = object{"type": "function", "name": "llmr_check"}
				data["tools"] = []object{{"type": "function", "name": "llmr_check", "description": "Return ready without external actions.", "parameters": object{"type": "object", "properties": object{}, "additionalProperties": false, "required": []string{}}, "strict": true}}
			}
		} else {
			data["messages"] = []object{{"role": "user", "content": VerifyMessage}}
			data["max_tokens"] = limit
			data["stream_options"] = object{"include_usage": true}
		}
		body, _ := json.Marshal(data)
		if len(body)+len(sel.Model)+1024 > maxProbeUnits {
			problem(w, 409, "probe_size", "The generated check history exceeded the input bound.")
			return false
		}
		rec := newReceipt(sel, true)
		w.Header().Set("X-LLMR-Decision-ID", rec.ID)
		if native {
			rec.Scope = "check"
		}
		v, d := g.admit(req, sel, body, &rec, history, false)
		if d != nil {
			problem(w, d.status, d.code, d.detail)
			return false
		}
		child, stop := v.context(ctx, sel, 60*time.Second)
		rec.Attempts = 1
		rec.Scope = "check"
		rec.Session = ""
		if native {
			s := &probeSink{sink: sink{http.Header{}}}
			result := responses.Forward(child, s, body, sel.target, func(c responses.Call) error {
				if turn != 0 || c.Type != "function_call" || c.Name != "llmr_check" {
					return errors.New("unexpected probe call")
				}
				return v.before(c)
			})
			rec.finish(result.Result, sel.model)
			if result.Completed {
				id, ok := checkOutput(s.output, turn)
				if !ok || turn == 0 && (len(result.Calls) != 1 || result.Calls[0].ID != id) {
					rec.Status = "failed"
					rec.Detail = "The model must call llmr_check with empty arguments and then reply ready after the matching tool result."
				} else if turn == 0 {
					for _, out := range s.output {
						input = append(input, out)
					}
					input = append(input, object{"type": "function_call_output", "call_id": id, "output": "ready"})
					history[id] = "function_call"
				}
			}
		} else {
			result := relay.Forward(child, sink{http.Header{}}, body, sel.target)
			rec.finish(result, sel.model)
			if result.Completed && (!result.HasText || result.Finish != "stop") {
				rec.Status = "failed"
				rec.Detail = "The endpoint returned no complete text. Check that the model supports streaming."
			}
		}
		if diagnostic.detail != "" {
			rec.Detail = diagnostic.detail
		}
		if rec.Known && (rec.Input > maxProbeUnits || rec.Output > limit) {
			rec.Status = "failed"
			rec.Detail = "The provider reported usage over the approved verification limit."
		}
		stop()
		v.settle(&rec)
		g.record(rec)
		if rec.Status != "completed" {
			problem(w, 502, "probe_failed", rec.Detail)
			return false
		}
	}
	return true
}

func (l *ledger) finishProbe(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	j, err := l.load(id)
	if err != nil || j == nil {
		return
	}
	if j.Held == 0 {
		_, _ = l.store.db.Exec("DELETE FROM jobs WHERE id=?", id)
	} else {
		j.Status = "closed"
		_ = l.save(j, false)
	}
}
