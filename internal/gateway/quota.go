package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Quota signals are provider observations, never a source of credentials,
// endpoint names or raw response headers. A missing signal stays unknown.
type Quota struct {
	ID                                     string     `json:"id"`
	Requests                               *int64     `json:"remaining_requests"`
	Tokens                                 *int64     `json:"remaining_tokens"`
	ResetAt                                *time.Time `json:"reset_at,omitempty"`
	Observed                               time.Time  `json:"observed_at"`
	Blocked                                bool       `json:"blocked"`
	revision                               string
	requestsUntil, tokensUntil, retryUntil time.Time
}

type quotaBook struct {
	mu      sync.Mutex
	entries map[string]Quota
}
type observer struct {
	base    http.RoundTripper
	gateway *Gateway
	id, rev string
}

func (o observer) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := o.base.RoundTrip(r)
	if err == nil {
		o.gateway.quotas.observe(o.id, o.rev, res.StatusCode, res.Header, time.Now().UTC())
	}
	return res, err
}

func remaining(h http.Header, k string) *int64 {
	v, e := strconv.ParseInt(strings.TrimSpace(h.Get(k)), 10, 64)
	if e != nil || v < 0 || v > 1<<53 {
		return nil
	}
	return &v
}
func resetTime(raw string, now time.Time) time.Time {
	raw = strings.TrimSpace(raw)
	var reset time.Time
	if t, e := http.ParseTime(raw); e == nil {
		reset = t
	} else if t, e := time.Parse(time.RFC3339, raw); e == nil {
		reset = t
	} else if n, e := strconv.ParseInt(raw, 10, 64); e == nil && n >= 0 {
		if n >= 1_000_000_000 {
			reset = time.Unix(n, 0).UTC()
		} else {
			reset = now.Add(time.Duration(n) * time.Second)
		}
	} else if d, e := time.ParseDuration(raw); e == nil {
		reset = now.Add(d)
	}
	if !reset.After(now) {
		return now.Add(time.Minute)
	}
	if reset.After(now.Add(24 * time.Hour)) {
		return now.Add(24 * time.Hour)
	}
	return reset
}
func (b *quotaBook) observe(id, rev string, status int, h http.Header, now time.Time) {
	req, tok := remaining(h, "X-RateLimit-Remaining-Requests"), remaining(h, "X-RateLimit-Remaining-Tokens")
	reqReset, tokReset := h.Get("X-RateLimit-Reset-Requests"), h.Get("X-RateLimit-Reset-Tokens")
	if req == nil {
		req = remaining(h, "Anthropic-Ratelimit-Requests-Remaining")
		reqReset = h.Get("Anthropic-Ratelimit-Requests-Reset")
	}
	if tok == nil {
		tok = remaining(h, "Anthropic-Ratelimit-Tokens-Remaining")
		tokReset = h.Get("Anthropic-Ratelimit-Tokens-Reset")
	}
	retry := status == http.StatusTooManyRequests || status == http.StatusServiceUnavailable && h.Get("Retry-After") != ""
	if req == nil && tok == nil && !retry {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries == nil {
		b.entries = map[string]Quota{}
	}
	q := b.entries[id]
	if q.revision != rev || q.ID == "" {
		q = Quota{ID: id, revision: rev}
	}
	q.Observed = now
	if req != nil {
		q.Requests = req
		q.requestsUntil = resetTime(reqReset, now)
	}
	if tok != nil {
		q.Tokens = tok
		q.tokensUntil = resetTime(tokReset, now)
	}
	if retry {
		q.retryUntil = resetTime(h.Get("Retry-After"), now)
	}
	b.entries[id] = q
}

// Show the time when all observed blockers expire. An earlier reset of
// an unrelated counter is insufficient to dispatch another request.
func (b *quotaBook) blockedUntil(id, revision string) time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	q, ok := b.entries[id]
	if !ok || q.revision != revision {
		return time.Time{}
	}
	now := time.Now().UTC()
	q = q.live(now)
	if !q.Blocked {
		return time.Time{}
	}
	until := q.retryUntil
	if q.Requests != nil && *q.Requests == 0 && q.requestsUntil.After(until) {
		until = q.requestsUntil
	}
	if q.Tokens != nil && *q.Tokens == 0 && q.tokensUntil.After(until) {
		until = q.tokensUntil
	}
	return until
}
func (q Quota) live(now time.Time) Quota {
	if !now.Before(q.requestsUntil) {
		q.Requests = nil
	}
	if !now.Before(q.tokensUntil) {
		q.Tokens = nil
	}
	q.Blocked = now.Before(q.retryUntil) || q.Requests != nil && *q.Requests == 0 || q.Tokens != nil && *q.Tokens == 0
	q.ResetAt = nil
	for _, t := range []time.Time{q.retryUntil, q.tokensUntil, q.requestsUntil} {
		if t.After(now) && (q.ResetAt == nil || t.Before(*q.ResetAt)) {
			q.ResetAt = &t
		}
	}
	return q
}
func (b *quotaBook) list(cfg settings) []Quota {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []Quota{}
	now := time.Now()
	for _, m := range cfg.Models {
		if q, ok := b.entries[m.ID]; ok && q.revision == m.Revision {
			if v := q.live(now); v.ResetAt != nil {
				out = append(out, v)
			} else {
				delete(b.entries, m.ID)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Called for previews and before dispatch. Locally debit the window until
// the provider supplies a more recent observation. No retries on exhaustion.
func (b *quotaBook) check(id, revision string, units, calls int, spend bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	q, ok := b.entries[id]
	if !ok || q.revision != revision {
		return nil
	}
	q = q.live(time.Now())
	if q.Blocked || q.Requests != nil && int64(calls) > *q.Requests {
		return errors.New("The provider quota is exhausted or too small. Wait for the window to reset.")
	}
	if q.Tokens != nil && (units < 0 || *q.Tokens < int64(units)) {
		return errors.New("The remaining token quota cannot cover this request. Set a smaller generation limit or wait for reset.")
	}
	if spend {
		if q.Requests != nil {
			n := *q.Requests - int64(calls)
			q.Requests = &n
		}
		if q.Tokens != nil {
			n := *q.Tokens - int64(units)
			q.Tokens = &n
		}
		b.entries[id] = q
	}
	return nil
}

func (g *Gateway) checkWindow(sel selection, body []byte, preview bool) *denial {
	b := &g.quotas
	b.mu.Lock()
	_, ok := b.entries[sel.ID]
	b.mu.Unlock()
	if !ok {
		return nil
	}
	var limits struct {
		N int `json:"n"`
		A int `json:"max_tokens"`
		B int `json:"max_completion_tokens"`
		C int `json:"max_output_tokens"`
	}
	units := -1
	if json.Unmarshal(body, &limits) == nil {
		out := max(limits.A, limits.B, limits.C)
		if out > 0 && out <= 1_000_000 && limits.N >= 0 && limits.N <= 128 {
			units = len(body) + len(sel.Model) + 1024 + out*max(1, limits.N)
		}
	}
	if err := b.check(sel.ID, sel.model.Revision, units, 1, !preview); err != nil {
		return &denial{429, "quota_exhausted", err.Error()}
	}
	return nil
}
