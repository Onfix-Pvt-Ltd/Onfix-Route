package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"llmr.local/internal/responses"
	"llmr.local/pkg/route"
)

// Session is the admin projection. Neither the caller's identity nor any
// prompt, arguments, results, or opaque reasoning items are journaled.
type Session struct {
	ToolNames []string   `json:"tool_names,omitempty"`
	ID        string     `json:"id"`
	Label     string     `json:"label"`
	Model     string     `json:"model"`
	Status    string     `json:"status"`
	Protocol  string     `json:"protocol"`
	Updated   time.Time  `json:"updated_at"`
	Spent     *float64   `json:"spent_usd"`
	Reserved  float64    `json:"reserved_usd"`
	Budget    float64    `json:"budget_usd"`
	Deadline  *time.Time `json:"deadline,omitempty"`
	Calls     []string   `json:"calls"`
	Group     string     `json:"gpu_group"`
}

type job struct {
	Session
	SingleTurn           bool
	Deployment, Revision string
	Issued               map[string]string
	Requests             map[string]bool
	Paid, Held           int64 // nano-USD. Round reservations up and budget down.
	Unknown, Busy        bool
}

type ledger struct {
	mu    sync.Mutex
	store *store
	slots map[string]int
	live  map[string]bool
}

func newLedger(s *store) (*ledger, error) {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS jobs(id TEXT PRIMARY KEY, state BLOB NOT NULL, updated INTEGER, visible INTEGER);
 CREATE INDEX IF NOT EXISTS job_activity ON jobs(visible,updated DESC);`)
	return &ledger{store: s, slots: map[string]int{}, live: map[string]bool{}}, err
}

func (l *ledger) digest(scope string, b []byte) string {
	h := hmac.New(sha256.New, []byte(l.store.key))
	h.Write([]byte(scope + "\x00"))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func (l *ledger) identity(r *http.Request) string {
	if id := r.Header.Get("X-Claude-Code-Session-Id"); id != "" && strings.HasPrefix(r.URL.Path, "/v1/messages") {
		return l.digest("claude", []byte(id))
	}
	for _, h := range []string{"Session-Id", "Thread-Id", "X-LLMR-Session", "X-LLMR-Task"} {
		if s := r.Header.Get(h); s != "" {
			return l.digest("session", []byte(s))
		}
	}
	return ""
}

func (l *ledger) load(id string) (*job, error) {
	if id == "" {
		return nil, nil
	}
	var b []byte
	err := l.store.db.QueryRow("SELECT state FROM jobs WHERE id=?", id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	var j job
	if err != nil || json.Unmarshal(b, &j) != nil || j.ID != id {
		return nil, errors.New("Cannot read session state. Check local storage.")
	}
	l.refresh(&j)
	return &j, nil
}

func (l *ledger) refresh(j *job) {
	if j.Status == "active" && !l.live[j.ID] && j.Busy {
		j.Status = "paused"
		j.Spent = nil
	}
	if j.Status != "closed" && j.Status != "paused" && j.Deadline != nil && time.Now().After(*j.Deadline) {
		j.Status = "expired"
	}
}

func (l *ledger) save(j *job, visible bool) error {
	j.Updated = time.Now().UTC()
	j.Reserved = float64(j.Held) / 1e9
	if j.Unknown {
		j.Spent = nil
	} else {
		v := float64(j.Paid) / 1e9
		j.Spent = &v
	}
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	_, err = l.store.db.Exec("INSERT OR REPLACE INTO jobs(id,state,updated,visible) VALUES(?,?,?,?)", j.ID, b, j.Updated.UnixNano(), visible)
	return err
}

func (l *ledger) list() ([]Session, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows, err := l.store.db.Query("SELECT state FROM jobs WHERE visible=1 ORDER BY updated DESC LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		var b []byte
		var j job
		if rows.Scan(&b) != nil || json.Unmarshal(b, &j) != nil {
			return nil, errors.New("invalid session journal")
		}
		l.refresh(&j)
		out = append(out, j.Session)
	}
	return out, rows.Err()
}

func (g *Gateway) end(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !bind(w, r, &in) {
		return
	}
	l := g.jobs
	l.mu.Lock()
	defer l.mu.Unlock()
	j, err := l.load(in.ID)
	if err != nil || j == nil || l.live[in.ID] || j.Status == "closed" {
		problem(w, 409, "session_busy", "Wait for the session to finish or refresh its status.")
		return
	}
	// Keep a tombstone and outstanding costs even after clearing the UI.
	j.Status = "closed"
	j.Issued = nil
	j.Requests = nil
	if l.save(j, false) != nil {
		problem(w, 500, "storage", "Could not close the session.")
		return
	}
	respond(w, object{"ok": true})
}

type denial struct {
	status       int
	code, detail string
}

func blocked(code, text string) *denial { return &denial{409, code, text} }

var storageFailure = &denial{500, "storage", "Cannot persist the request safely. Check gateway storage."}

type lease struct {
	l                       *ledger
	j                       *job
	hold                    int64
	durable, visible, check bool
}

func (v *lease) context(ctx context.Context, sel selection, limit time.Duration) (context.Context, func()) {
	if d := v.j.Deadline; d != nil {
		limit = min(limit, time.Until(*d))
	}
	return sel.context(ctx, limit)
}

// Reserve before releasing the admission lock. SQLite is exclusively owned by
// this gateway. A persisted Busy bit without a live owner means a crash.
func (g *Gateway) admit(r *http.Request, sel selection, body []byte, rec *Receipt, history map[string]string, preview bool) (*lease, *denial) {
	l := g.jobs
	id := l.identity(r)
	m := sel.model
	check := rec.Scope == "check"
	if !check {
		rec.Scope = "request"
	}
	if id != "" && !check {
		rec.Session = id
		rec.TaggedTask = taggedTask(r)
		rec.Scope = "session"
	}
	requestID := r.Header.Get("Idempotency-Key")
	if requestID == "" {
		requestID = r.Header.Get("X-LLMR-Request-ID")
	}
	if id == "" && requestID != "" {
		id = l.digest("request", []byte(requestID))
	}
	// Hash and bound untrusted request bytes outside the shared admission lock.
	var fingerprint, key string
	if id != "" {
		fingerprint = l.digest("payload", body)
	}
	if requestID != "" {
		key = l.digest("idempotency", []byte(requestID))
	}
	var hold int64
	if m.BudgetUSD > 0 {
		var fields map[string]json.RawMessage
		if json.Unmarshal(body, &fields) != nil {
			return nil, blocked("unbounded_charge", "Cannot read the configured generation bound.")
		}
		limit := fields["max_output_tokens"]
		if m.Protocol == "chat" || m.Protocol == "messages" {
			limit = fields["max_tokens"]
			if limit == nil {
				limit = fields["max_completion_tokens"]
			}
		}
		var output int
		count := 1
		if json.Unmarshal(limit, &output) != nil || fields["n"] != nil && json.Unmarshal(fields["n"], &count) != nil {
			return nil, blocked("unbounded_charge", "Use a bounded generation and a valid choice count.")
		}
		var ok bool
		hold, ok = route.ChargeBound(m, len(body)+len(m.Model)+1024, output, count)
		if !ok {
			return nil, blocked("unbounded_charge", "Prices and a bounded generation are required.")
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	j, err := l.load(id)
	if err != nil {
		return nil, storageFailure
	}
	now := time.Now().UTC()
	if j == nil {
		if id == "" {
			id = rec.ID
		}
		j = &job{Session: Session{ID: id, Label: m.Label, Model: m.Model, Protocol: m.Protocol, Group: m.GPUGroup, Budget: m.BudgetUSD, Calls: []string{}}, Deployment: m.ID, Revision: m.Revision, Issued: map[string]string{}, Requests: map[string]bool{}}
		if m.DeadlineSeconds > 0 {
			d := now.Add(time.Duration(m.DeadlineSeconds) * time.Second)
			j.Deadline = &d
		}
	} else {
		switch {
		case j.SingleTurn:
			return nil, blocked("task_finished", "This invoice task ID has already been used. Check its result before starting another task.")
		case j.Status == "closed":
			return nil, blocked("session_closed", "This session was closed. Start a fresh thread.")
		case j.Status == "paused":
			return nil, blocked("session_paused", "Action status unknown. Inspect outstanding effects in Codex and the LLMR session before starting a fresh thread.")
		case j.Status == "expired":
			return nil, &denial{408, "session_expired", "The session deadline has passed. Start a new thread."}
		case l.live[id]:
			return nil, blocked("session_busy", "A request is already running in this session.")
		case m.ID != j.Deployment || m.Revision != j.Revision || m.Protocol != j.Protocol:
			return nil, blocked("binding_changed", "This session's deployment changed. Review the connection and start a new thread.")
		}
	}
	for call, kind := range history {
		if j.Issued[call] != kind {
			return nil, blocked("tool_mismatch", "A tool result does not match a call issued in this session. Check the replayed history.")
		}
	}
	for _, call := range j.Calls {
		if history[call] == "" {
			return nil, blocked("tool_pending", "Return every outstanding tool result with its original call ID before continuing.")
		}
	}
	if len(j.Requests) >= 8192 {
		return nil, blocked("session_full", "Start a new thread. This session reached its request limit.")
	}
	if j.Requests[fingerprint] || requestID != "" && j.Requests[key] {
		return nil, blocked("duplicate_request", "This request was already submitted. Check the earlier result before continuing.")
	}
	if m.GPUGroup != "" && l.slots[strings.ToLower(m.GPUGroup)] >= m.GPUSlots {
		return nil, &denial{429, "gpu_busy", "All slots on this GPU are in use. Wait for an active request to finish."}
	}
	if m.BudgetUSD > 0 {
		if hold > int64(math.Floor(m.BudgetUSD*1e9))-j.Paid-j.Held {
			return nil, blocked("budget_exceeded", "The remaining budget cannot cover this request. Reduce the input or output limit and check pending charges.")
		}
	}
	visible := rec.Session != ""
	durable := visible || check || requestID != "" || m.BudgetUSD > 0
	v := &lease{l: l, j: j, hold: hold, durable: durable, visible: visible, check: check}
	if d := g.checkWindow(sel, body, preview); d != nil {
		return nil, d
	}
	if preview {
		return v, nil
	}
	j.Held += hold
	j.SingleTurn = sel.pilot != nil
	j.Busy = true
	j.Status = "active"
	j.Calls = []string{}
	j.ToolNames = nil
	if fingerprint != "" {
		j.Requests[fingerprint] = true
	}
	if requestID != "" {
		j.Requests[key] = true
	}
	if durable && l.save(j, visible) != nil {
		return nil, storageFailure
	}
	l.live[id] = true
	if m.GPUGroup != "" {
		l.slots[strings.ToLower(m.GPUGroup)]++
	}
	return v, nil
}

func (v *lease) before(c responses.Call) error {
	l, j := v.l, v.j
	l.mu.Lock()
	defer l.mu.Unlock()
	if !v.visible && !v.check || len(j.Issued) >= 4096 || len(j.Calls) >= 128 {
		return errors.New("call cannot be admitted")
	}
	if j.Issued[c.ID] != "" {
		// Record the blocked ID for operator review without exposing another call to the client.
		j.Calls = append(j.Calls, c.ID)
		return errors.New("call cannot be replayed")
	}
	j.Issued[c.ID] = c.Type
	j.Calls = append(j.Calls, c.ID)
	// Never persist user-defined tool names, which may contain private
	// service identifiers. Only label known Claude Code built-ins.
	if j.Protocol == "messages" {
		switch c.Name {
		case "Read", "Write", "Edit", "Bash", "PowerShell", "Glob", "Grep", "TodoWrite", "Agent", "llmr_check":
			j.ToolNames = append(j.ToolNames, c.Name)
		default:
			j.ToolNames = append(j.ToolNames, "Custom tool")
		}
	}
	return l.save(j, v.visible)
}

func (v *lease) settle(rec *Receipt) {
	l, j := v.l, v.j
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.live, j.ID)
	if j.Group != "" {
		l.slots[strings.ToLower(j.Group)]--
	}
	j.Busy = false
	rec.Tools = slices.Clone(j.Calls)
	rec.ToolNames = slices.Clone(j.ToolNames)
	if rec.Cost != nil && rec.Known && rec.Status == "completed" {
		j.Held -= v.hold
		paid := math.Ceil(*rec.Cost * 1e9)
		if paid > 1e18 {
			paid = 1e18
		}
		j.Paid = min(int64(1e18), j.Paid+int64(paid))
	} else {
		j.Unknown = true
		rec.Reserved = float64(v.hold) / 1e9
	}
	if rec.Status != "completed" {
		j.Status = "paused"
		if len(j.Calls) > 0 {
			rec.Status = "interrupted"
			rec.Detail = "Action status unknown. Check the listed tool calls in the client before starting another thread."
		}
	} else if j.SingleTurn && !j.Unknown {
		// A completed invoice has no continuation. Keep its replay tombstone
		// and receipt without crowding the active agent session list.
		j.Status = "closed"
		j.Requests = nil
		v.visible = false
	} else if len(j.Calls) > 0 {
		j.Status = "waiting"
	}
	if !v.durable {
		return
	}
	var err error
	if !v.visible && j.Held == 0 && strings.HasPrefix(j.ID, "dec_") {
		_, err = l.store.db.Exec("DELETE FROM jobs WHERE id=?", j.ID)
	} else {
		err = l.save(j, v.visible)
	}
	if err != nil {
		log.Print("Could not settle a reservation. The earlier hold remains in place.")
	}
}
