package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/messages"
	"llmr.local/internal/responses"
	"llmr.local/pkg/route"
)

const maxProbeUnits = 16384

// ProbeCeiling covers all generation turns. The adapter contract requires
// unbilled token counting. Probe input and output are bounded at dispatch.
func ProbeCeiling(m route.Model) (float64, error) {
	turns, limit := 2, 128
	if m.Protocol == "chat" {
		turns, limit = 1, 32
	}
	if m.OutputLimit > 0 {
		limit = min(m.OutputLimit, limit)
	}
	m.OutputLimit, m.BudgetUSD = limit, 1
	n, ok := route.ChargeBound(m, maxProbeUnits, limit, 1)
	if !ok {
		return 0, errors.New("Supply input and output rates to price the conformance check.")
	}
	return float64(n*int64(turns)) / 1e9, nil
}

// A tool stream may arrive in one buffered write. Collect the validated
// synthetic events only, never a real conversation.
type messageProbe struct {
	sink
	raw bytes.Buffer
}

func (p *messageProbe) Write(b []byte) (int, error) {
	if p.raw.Len()+len(b) > 256<<10 {
		return 0, errors.New("probe reply too large")
	}
	return p.raw.Write(b)
}
func (p *messageProbe) valid(turn int) bool {
	var text, args strings.Builder
	blocks := 0
	normalized := bytes.ReplaceAll(p.raw.Bytes(), []byte("\r\n"), []byte("\n"))
	normalized = bytes.ReplaceAll(normalized, []byte("\r"), []byte("\n"))
	for _, frame := range bytes.Split(normalized, []byte("\n\n")) {
		var payload bytes.Buffer
		for _, line := range bytes.Split(frame, []byte("\n")) {
			if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				payload.Write(data)
				payload.WriteByte('\n')
			}
		}
		if payload.Len() == 0 {
			continue
		}
		var ev struct {
			Type  string
			Block struct {
				Type, Text, Name string
				Input            map[string]any
			} `json:"content_block"`
			Delta struct {
				Text    string
				Partial string `json:"partial_json"`
			}
		}
		if json.Unmarshal(payload.Bytes(), &ev) != nil {
			return false
		}
		if ev.Type == "content_block_start" {
			blocks++
			if turn == 0 && (ev.Block.Type != "tool_use" || ev.Block.Name != "llmr_check" || len(ev.Block.Input) != 0) {
				return false
			}
			if turn == 1 && ev.Block.Type != "text" {
				return false
			}
			text.WriteString(ev.Block.Text)
		}
		if ev.Type == "content_block_delta" {
			text.WriteString(ev.Delta.Text)
			args.WriteString(ev.Delta.Partial)
		}
	}
	if turn == 1 {
		return strings.TrimSpace(text.String()) == "ready"
	}
	var object map[string]any
	return blocks == 1 && (args.Len() == 0 || json.Unmarshal([]byte(args.String()), &object) == nil && object != nil && len(object) == 0)
}

func (g *Gateway) probeMessages(w http.ResponseWriter, r *http.Request, sel selection) bool {
	r.Header.Set("Anthropic-Version", messagesVersion)
	r.Header.Set("X-LLMR-Session", token("probe_"))
	defer g.jobs.finishProbe(g.jobs.identity(r))
	r.URL.RawQuery = "beta=true"
	input := []object{{"role": "user", "content": "Call llmr_check with no arguments. When its result arrives, reply with just the word ready."}}
	tools := []object{{"name": "llmr_check", "description": "Return ready without any external actions.", "input_schema": object{"type": "object", "properties": object{}, "additionalProperties": false}}}
	body, _ := json.Marshal(object{"model": "auto", "messages": input, "tools": tools})
	check := newReceipt(sel, false)
	check.Scope = "count"
	if err := g.quotas.check(sel.ID, sel.model.Revision, 0, 1, true); err != nil {
		problem(w, 429, "quota_exhausted", err.Error())
		return false
	}
	if !g.countMessage(sink{http.Header{}}, r, sel, body, &check) {
		detail := check.Detail
		if detail == "" {
			detail = "This deployment must support POST /v1/messages/count_tokens and return a positive input_tokens count."
		}
		problem(w, 502, "count_failed", detail)
		return false
	}
	diagnostic := diagnose(&sel)
	history := map[string]string{}
	limit := 128
	if sel.model.OutputLimit > 0 {
		limit = min(limit, sel.model.OutputLimit)
	}
	for turn := 0; turn < 2; turn++ {
		data := object{"model": "auto", "messages": input, "max_tokens": limit, "stream": true, "tools": tools}
		if turn == 0 {
			data["tool_choice"] = object{"type": "tool", "name": "llmr_check"}
		} else {
			data["tool_choice"] = object{"type": "none"}
		}
		body, _ = json.Marshal(data)
		if len(body)+len(sel.Model)+1024 > maxProbeUnits {
			problem(w, 409, "probe_size", "The generated check history exceeded the input bound.")
			return false
		}
		rec := newReceipt(sel, true)
		rec.Scope = "check"
		w.Header().Set("X-LLMR-Decision-ID", rec.ID)
		v, d := g.admit(r, sel, body, &rec, history, false)
		if d != nil {
			problem(w, d.status, d.code, d.detail)
			return false
		}
		ctx, cancel := v.context(r.Context(), sel, 60*time.Second)
		rec.Attempts = 1
		dest := &messageProbe{sink: sink{http.Header{}}}
		result := messages.Forward(ctx, dest, body, sel.target, r.Header, r.URL.RawQuery, false, func(c responses.Call) error {
			if turn != 0 || c.Type != "tool_use" || c.Name != "llmr_check" {
				return errors.New("unexpected verification tool")
			}
			return v.before(c)
		})
		cancel()
		rec.finish(result.Result, sel.model)
		if diagnostic.detail != "" {
			rec.Detail = diagnostic.detail
		}
		if result.Completed {
			if !result.UsageKnown || result.Input > maxProbeUnits || result.Output > limit || !dest.valid(turn) || turn == 0 && (len(result.Calls) != 1 || result.Finish != "tool_use") || turn == 1 && (len(result.Calls) != 0 || result.Finish != "end_turn") {
				rec.Status = "failed"
				rec.Detail = "Expected a streamed llmr_check call with empty input, a matching result, a final ready reply and valid usage."
			} else if turn == 0 {
				id := result.Calls[0].ID
				input = append(input, object{"role": "assistant", "content": []object{{"type": "tool_use", "name": "llmr_check", "id": id, "input": object{}}}}, object{"role": "user", "content": []object{{"type": "tool_result", "tool_use_id": id, "content": "ready"}}})
				history[id] = "tool_use"
			}
		}
		v.settle(&rec)
		g.record(rec)
		if rec.Status != "completed" {
			problem(w, 502, "probe_failed", rec.Detail)
			return false
		}
	}
	return true
}
