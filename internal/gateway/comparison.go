package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	cases "llmr.local/eval/fixture"
	"llmr.local/eval/pilot"
	"llmr.local/pkg/route"
)

const quoteLife = 10 * time.Minute
const maxPreviews = 4

// TestRequest contains private inputs. Only the redacted Run and Observation
// types below are durable. Cases and answers never enter activity or logs.
type TestRequest struct {
	Suite       string       `json:"suite"`
	IDs         []string     `json:"ids"`
	Cap         *float64     `json:"cap_usd"`
	First       int          `json:"first_ms"`
	Total       int          `json:"total_ms"`
	Limit       int          `json:"max_tokens"`
	Cases       []pilot.Case `json:"cases,omitempty"`
	Independent bool         `json:"independent,omitempty"`
}
type Target struct {
	ID         string  `json:"id"`
	Label      string  `json:"label"`
	Model      string  `json:"model"`
	Origin     string  `json:"origin"`
	Revision   string  `json:"revision"`
	Local      bool    `json:"local"`
	Ceiling    float64 `json:"ceiling_usd"`
	InputRate  float64 `json:"input_rate"`
	OutputRate float64 `json:"output_rate"`
}
type TestPlan struct {
	Groups  int      `json:"groups,omitempty"`
	Suite   string   `json:"suite"`
	Models  []Target `json:"models"`
	Calls   int      `json:"calls"`
	Cap     float64  `json:"cap_usd"`
	Ceiling float64  `json:"ceiling_usd"`
	First   int      `json:"first_ms"`
	Total   int      `json:"total_ms"`
	Limit   int      `json:"max_tokens"`
}
type PublicTask struct {
	ID       string          `json:"id"`
	Family   string          `json:"family"`
	Messages []cases.Message `json:"messages"`
}
type Quote struct {
	TestPlan
	Token     string       `json:"token"`
	Expires   time.Time    `json:"expires_at"`
	Tasks     []PublicTask `json:"tasks"`
	WithinCap bool         `json:"within_cap"`
}
type Run struct {
	TestPlan
	ID       string           `json:"id"`
	Status   string           `json:"status"`
	Done     int              `json:"done"`
	Created  time.Time        `json:"created_at"`
	Finished *time.Time       `json:"finished_at,omitempty"`
	Cost     *float64         `json:"total_usd"`
	Held     float64          `json:"held_usd"`
	Detail   string           `json:"detail"`
	Scores   []route.Evidence `json:"scores"`
	Eligible bool             `json:"eligible"`
	Reason   string           `json:"reason"`
}
type Report struct {
	Run
	Rows []route.Observation `json:"rows"`
}
type batch struct {
	Quote
	fixtures []cases.Task
	keys     []string
	seals    []string
	groups   []int
	reserves [][]int64
	units    []int
	timer    *time.Timer
}
type laboratory struct {
	mu      sync.Mutex
	replay  sync.Mutex
	store   *store
	quotes  map[string]*batch
	active  string
	cancel  context.CancelFunc
	workers sync.WaitGroup
	closed  bool
}

func (l *laboratory) close() {
	l.mu.Lock()
	l.closed = true
	if l.cancel != nil {
		l.cancel()
	}
	for _, q := range l.quotes {
		q.timer.Stop()
	}
	clear(l.quotes)
	l.mu.Unlock()
	l.workers.Wait()
}

func (g *Gateway) testHandlers() {
	mux := g.mux
	mux.HandleFunc("GET /admin/lab", g.labSources)
	mux.HandleFunc("POST /admin/lab/replay", g.labAnalysis)
	mux.HandleFunc("POST /admin/lab/template", g.labAnalysis)
	mux.HandleFunc("POST /admin/lab/match", g.labAnalysis)
	mux.HandleFunc("POST /admin/lab/scorecard", g.scorecard)
	mux.HandleFunc("POST /admin/lab/tasks", g.wholeTasks)
	mux.HandleFunc("POST /admin/lab/tasks/report", g.wholeReport)
	mux.HandleFunc("GET /admin/tests", g.listRuns)
	mux.HandleFunc("GET /admin/tests/report", g.fetchReport)
	mux.HandleFunc("POST /admin/tests/preview", g.previewTests)
	mux.HandleFunc("POST /admin/tests/run", g.startTests)
	mux.HandleFunc("POST /admin/tests/cancel", g.cancelTests)
	mux.HandleFunc("POST /admin/tests/profile", g.setProfile)
	mux.HandleFunc("POST /admin/tests/feedback", g.feedback)
	mux.HandleFunc("POST /admin/tests/sample", g.sample)
}
func (g *Gateway) previewTests(w http.ResponseWriter, r *http.Request) {
	var req TestRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6<<20))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		problem(w, 400, "invalid_suite", "Provide comparison settings and a JSON array of invoice cases under 6 MiB.")
		return
	}
	q, err := g.makeQuote(req)
	if err != nil {
		problem(w, 400, "cannot_compare", err.Error())
		return
	}
	if q.WithinCap {
		l := g.lab
		l.mu.Lock()
		if len(l.quotes) >= maxPreviews {
			var oldest *batch
			for _, v := range l.quotes {
				if oldest == nil || v.Expires.Before(oldest.Expires) {
					oldest = v
				}
			}
			oldest.timer.Stop()
			delete(l.quotes, oldest.Token)
		}
		q.Token = token("preview_")
		key := q.Token
		q.timer = time.AfterFunc(quoteLife, func() { l.mu.Lock(); delete(l.quotes, key); l.mu.Unlock() })
		if !l.closed {
			l.quotes[key] = q
		}
		l.mu.Unlock()
	}
	respond(w, q.Quote)
}

func testBody(t cases.Task, maxTokens int) []byte {
	// Never serialize the fixture, its grader, private group, or answer.
	b, _ := json.Marshal(object{"model": "auto", "messages": t.Messages, "stream": true, "stream_options": object{"include_usage": true}, "max_tokens": maxTokens})
	return b
}

// An operator preview needs the price even when the connection has no
// per-session budget. Apply the configured budget independently at admission.
func testCharge(m route.Model, t cases.Task, limit int) (int64, int, bool) {
	units := len(testBody(t, limit)) + len(m.Model) + 1024
	priced := m
	priced.OutputLimit, priced.BudgetUSD = limit, 1
	amount, ok := route.ChargeBound(priced, units, limit, 1)
	return amount, units + limit, ok && (m.BudgetUSD == 0 || amount <= int64(math.Floor(m.BudgetUSD*1e9)))
}
func (g *Gateway) makeQuote(req TestRequest) (*batch, error) {
	b := &batch{}
	b.Expires = time.Now().UTC().Add(quoteLife)
	b.Suite = req.Suite
	if req.Suite != "holdout" && (req.Independent || len(req.Cases) > 0 && req.Suite != "study") {
		return nil, errors.New("Choose a private study or holdout for invoice cases. Only a holdout requires independence confirmation.")
	}
	suite := req.Suite
	if suite == "demo" {
		suite = "screen"
		req.First, req.Total, req.Limit = 2000, 15000, 256
	} else {
		if len(req.IDs) < 2 || len(req.IDs) > 4 {
			return nil, errors.New("Choose a reference and one to three different Chat models.")
		}
		if req.Cap == nil || *req.Cap < 0 || *req.Cap > 1e6 || req.First < 1 || req.Total < req.First || req.Total > 120000 || req.Limit < 16 || req.Limit > 8192 {
			return nil, errors.New("Enter a nonnegative cap up to $1,000,000, ordered deadlines up to 120,000 ms and 16 to 8,192 output tokens.")
		}
		b.Cap = *req.Cap
	}
	b.First, b.Total, b.Limit = req.First, req.Total, req.Limit
	if suite == "holdout" && (len(req.IDs) != 2 || !req.Independent) {
		return nil, errors.New("Choose exactly one challenger and confirm fresh, independent invoice groups for the holdout.")
	}
	tasks, err := pilot.Tasks(suite, req.Cases)
	if err != nil {
		return nil, err
	}
	b.fixtures = tasks
	for _, t := range tasks {
		b.Tasks = append(b.Tasks, PublicTask{t.ID, t.Family, t.Messages})
	}
	if req.Suite == "demo" {
		b.Models = []Target{{ID: "sample_ref", Label: "Sample reference", Model: "reference", Origin: "Simulated", Local: true, Revision: "demo-v1"}, {ID: "sample_small", Label: "Sample compact", Model: "compact", Origin: "Simulated", Local: true, Revision: "demo-v1"}}
		b.Calls = len(tasks) * len(b.Models)
		b.WithinCap = true
		return b, nil
	}
	seen := map[string]bool{}
	var all int64
	for _, id := range req.IDs {
		if id == "" || id == "demo" {
			return nil, errors.New("Choose a verified Chat connection for each model.")
		}
		sel, e := g.selectFor("", id)
		if e != nil {
			return nil, e
		}
		m := sel.model
		if m.Protocol != "chat" || m.InputRate == nil || m.OutputRate == nil {
			return nil, errors.New("Each model needs verified Chat Completions and both token prices. Enter zero explicitly for a free runtime.")
		}
		if m.OutputLimit > 0 && m.OutputLimit < b.Limit || m.DeadlineSeconds > 0 && m.DeadlineSeconds*1000 < b.Total {
			return nil, fmt.Errorf("Choose limits within %s's configured output and time bounds.", m.Label)
		}
		key := m.BaseURL + "\x00" + m.Model
		if seen[key] {
			return nil, errors.New("Choose distinct deployments. Two labels point to the same endpoint and model.")
		}
		seen[key] = true
		// Bound every task separately. The whole run is reserved before turn one.
		var reserve int64
		units := 0
		var amounts []int64
		for _, t := range tasks {
			amount, n, ok := testCharge(m, t, b.Limit)
			if !ok || amount > 1e15-reserve {
				return nil, fmt.Errorf("A test would exceed the pricing or budget limits for %s. Reduce the output limit.", m.Label)
			}
			reserve += amount
			units += n
			amounts = append(amounts, amount)
		}
		if err := g.quotas.check(id, m.Revision, units, len(tasks), false); err != nil {
			return nil, err
		}
		b.reserves = append(b.reserves, amounts)
		b.units = append(b.units, units)
		b.keys = append(b.keys, g.selectionSeal(sel))
		b.Models = append(b.Models, Target{m.ID, m.Label, m.Model, sel.Destination, m.Revision, m.Local, float64(reserve) / 1e9, *m.InputRate, *m.OutputRate})
		all += reserve
	}
	b.Calls = len(tasks) * len(b.Models)
	b.Ceiling = float64(all) / 1e9
	b.WithinCap = all <= int64(math.Floor(b.Cap*1e9))
	if suite == "holdout" || suite == "study" {
		groups := map[string]int{}
		for _, c := range req.Cases {
			for kind, text := range map[string]string{"group": c.Group, "document": c.Document} {
				normalized := strings.Join(strings.Fields(strings.ToLower(text)), "")
				seal := g.jobs.digest("holdout-"+kind, []byte(normalized))
				if kind == "group" {
					ordinal, seen := groups[seal]
					if !seen {
						ordinal = len(groups) + 1
						groups[seal] = ordinal
					}
					b.groups = append(b.groups, ordinal)
					if seen {
						continue
					}
				}
				b.seals = append(b.seals, seal)
			}
		}
		if suite == "study" {
			b.Groups = len(groups)
		}
		if err := g.lab.fresh(b.seals); err != nil {
			return nil, err
		}
	}
	return b, nil
}
func (g *Gateway) selectionSeal(sel selection) string {
	raw, _ := json.Marshal(sel.model)
	return g.jobs.digest("approved-deployment", append(raw, sel.target.Key...))
}
func (g *Gateway) currentTarget(b *batch, index int) (selection, error) {
	sel, e := g.selectFor("", b.Models[index].ID)
	if e != nil || g.selectionSeal(sel) != b.keys[index] {
		return selection{}, errors.New("A deployment, credential or destination policy changed. Preview the comparison again.")
	}
	return sel, nil
}
