package gateway

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"llmr.local/internal/strictjson"
)

// Store only facts from the most recent attempt for this account, model and
// protocol. Policy, availability and freshness are recomputed at display time.
type replyEvidence struct {
	CheckedAt   time.Time `json:"checked_at,omitzero"`
	LastSuccess time.Time `json:"last_success,omitzero"`
	RetryAt     time.Time `json:"retry_at,omitzero"`
	LatencyMS   float64   `json:"latency_ms,omitempty"`
	Action      string    `json:"action,omitempty"`
}

type modelHealth struct {
	replyEvidence
	State      string `json:"state"`
	Compatible bool   `json:"compatible"`
	CanCheck   bool   `json:"can_check"`
	CheckID    string `json:"check_id,omitempty"`
}

const (
	replyFreshness = 24 * time.Hour
	replyCheckText = "Reply only OK"
)

// Preflight runs locally for every catalog entry, including old profiles.
// Methods and visibility are filtered by the provider adapter during listing.
// This cannot establish account quota, billing or a working inference route.
func (e *entry) preflight(name string) {
	spec, ok := providers[name]
	legacy := name == "openai" && e.Protocol == "chat"
	switch {
	case !ok || (e.Protocol != spec.protocol && !legacy):
		e.Unsupported = "This model’s protocol has changed. Refresh models before using it."
	case !validName(e.Model, 200) || strings.TrimSpace(e.Model) != e.Model || (spec.local && cloudModel(e.Model)):
		e.Unsupported = "This listing cannot be used with the selected provider."
	case e.OutputLimit < 0:
		e.Unsupported = "This listing has an invalid output allowance. Refresh the catalog."
	case spec.local && !allowedTextModel(name, e.Model, nil):
		e.Unsupported = "This model appears to use a different output format. Choose a text model."
	}
}

func (m *workspaceItem) applyHealth(a *account, e entry, localOnly bool, now time.Time) {
	h := &modelHealth{State: "untested", Compatible: !e.Missing && e.Unsupported == "", CanCheck: true}
	m.Health = h
	if e.Evidence != nil {
		h.replyEvidence = *e.Evidence
	}
	block := func(state, action, detail string) {
		h.State, h.Action, h.CanCheck = state, action, false
		m.Status, m.Detail = "blocked", detail
		if state == "unavailable" {
			m.Status = "unavailable"
		}
	}
	switch {
	case e.Missing:
		block("unavailable", "refresh", "No longer listed. Choose another model.")
	case e.Unsupported != "":
		block("unavailable", "switch", e.Unsupported)
	case !m.Local && localOnly:
		block("blocked", "policy", "Local only is on.")
	case !m.Local && a.credential.Key == "":
		block("blocked", "provider", "Reconnect this provider.")
	case h.RetryAt.After(now):
		block("limited", "wait", "This model is temporarily rate limited. Wait for the next request window.")
		if e.Detail != "" {
			m.Detail = e.Detail
		}
	case !e.Ready && e.Detail != "":
		h.State = "issue"
		if h.Action == "" || h.Action == "wait" {
			h.Action = "retry"
		}
	case a.problem != "":
		h.State, h.Action, m.Detail = "stale", "refresh", "Refresh failed. Using the previous model list."
	case e.Ready && (h.LastSuccess.IsZero() || now.Sub(h.LastSuccess) >= replyFreshness):
		h.State, m.Detail = "stale", "A previous reply worked. Check again for current availability."
	case e.Ready:
		m.Status, h.State = "ready", "ready"
	}
	if !h.RetryAt.After(now) {
		h.RetryAt = time.Time{}
	}
}

// A check is a user-initiated chat turn with fixed input. The picker receives
// one approval ID per listing, shared by all open tabs. Consume it under the
// store lock before any I/O. A lost response never permits replay.
func (g *Gateway) workspaceCheck(w http.ResponseWriter, r *http.Request) {
	if !g.session(r) || r.Header.Get("Origin") != g.base {
		problem(w, 403, "dashboard_only", "Confirm a reply check in LLMR Chat.")
		return
	}
	var in struct {
		ID, Revision string
		CheckID      string `json:"check_id"`
		Confirm      bool
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil || strictjson.Decode(data, &in) != nil || !in.Confirm || in.CheckID == "" || in.Revision == "" || !strings.HasPrefix(in.ID, "ws_") {
		problem(w, 400, "check_confirmation", "Review this model and confirm one reply check.")
		return
	}
	s := g.store
	s.mu.Lock()
	if s.space.checking[in.ID] || !matches(s.space.checks[in.ID], in.CheckID) {
		s.mu.Unlock()
		problem(w, 409, "check_changed", "This check is already in progress or its approval expired. Review the latest result before checking again.")
		return
	}
	delete(s.space.checks, in.ID)
	s.space.checking[in.ID] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.space.checking, in.ID)
		s.mu.Unlock()
	}()
	g.runWorkspaceRequest(w, r, workspaceRequest{ID: in.ID, Revision: in.Revision, Messages: []chatTurn{{Role: "user", Content: replyCheckText}}}, true)
}

func (g *Gateway) recordReplyEvidence(a *account, id string, rec Receipt, action string, retry time.Time) error {
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.space.Accounts[a.Provider]
	if cur == nil || cur.Revision != a.Revision {
		return nil
	}
	for i, row := range cur.Catalog {
		if row.Missing || row.Unsupported != "" || cur.id(row) != id {
			continue
		}
		// Evidence from a retired contract or an older overlapping request
		// cannot supersede the new listing or the more recent attempt.
		if row.Evidence != nil && row.Evidence.CheckedAt.After(rec.At) {
			return nil
		}
		if cur != a {
			matched := false
			for _, prior := range a.Catalog {
				if a.id(prior) == id && prior.OutputLimit == row.OutputLimit {
					matched = true
					break
				}
			}
			if !matched {
				return nil
			}
		}
		ev := &replyEvidence{CheckedAt: rec.At, LatencyMS: rec.TotalMS, Action: action, RetryAt: retry}
		if row.Evidence != nil {
			ev.LastSuccess = row.Evidence.LastSuccess
		}
		row.Ready = rec.Status == "completed"
		if row.Ready {
			ev.LastSuccess = rec.At
			ev.Action = ""
		}
		row.Detail, row.Evidence = rec.Detail, ev
		next := *cur
		next.Catalog = append([]entry(nil), cur.Catalog...)
		next.Catalog[i] = row
		delete(s.space.checks, id)
		return s.saveAccount(a.Provider, &next)
	}
	return nil
}

func recoveryAction(code, reason string) string {
	switch code {
	case "subscription_sharing_usage_limit_exceeded":
		return "usage"
	case "insufficient_quota", "billing_required":
		return "billing"
	case "credential_rejected", "access_denied", "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context", "subscription_sharing_invalid_user", "subscription_sharing_user_not_eligible", "invalid_api_key", "token_expired":
		return "provider"
	case "model_not_found", "unsupported_model":
		return "refresh"
	case "invalid_request_error", "unsupported_parameter", "subscription_sharing_unsupported_capability", "reply_format", "empty_reply", "tool_call_blocked":
		return "switch"
	}
	if reason == "upstream_unreachable" {
		return "provider"
	}
	return "retry"
}

var errRateWait = errors.New("This model is temporarily rate limited. Wait for the next request window.")

func workspaceFailure(code, reason, fallback string) (string, string) {
	switch code {
	case "model_not_found", "unsupported_model":
		return code, "This model is unavailable. Refresh models in Providers and choose another."
	case "context_length_exceeded", "max_output_tokens":
		return code, "The model ran out of room. Try a shorter message or start a new chat."
	case "rate_limit_exceeded":
		return code, "The provider is limiting requests. Wait before trying again."
	case "insufficient_quota":
		return code, "The account has insufficient quota. Check the provider’s billing settings."
	case "invalid_api_key", "token_expired":
		return code, "The provider rejected this credential. Reconnect in Providers."
	}
	switch reason {
	case "invalid_upstream_response":
		return "reply_format", "The provider sent an unexpected reply format. Check the model and protocol before trying again."
	case "upstream_stream_interrupted", "upstream_response_incomplete", "deadline_exceeded":
		return "reply_interrupted", "The reply ended early. The provider may have counted this request. Check Activity before sending again."
	case "upstream_response_failed":
		return "reply_failed", "The provider reported a failed reply. Check its status or choose another model."
	case "tool_call_blocked":
		return reason, "This model requested a tool. Choose a model that can answer in plain text."
	case "upstream_unreachable":
		return reason, "Couldn’t reach the provider. Check the connection or start the local model server."
	}
	return code, fallback
}
