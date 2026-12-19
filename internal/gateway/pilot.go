package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"llmr.local/eval/extract"
	"llmr.local/eval/pilot"
	"llmr.local/pkg/route"
)

const evidenceLife = 7 * 24 * time.Hour

// A limited rollout for one precommitted stateless contract. Reference and
// challenger revisions, token bounds and both deadlines are immutable.
type PilotProfile struct {
	CandidateOrigin   string    `json:"candidate_origin"`
	Example           string    `json:"example"`
	Origin            string    `json:"origin"`
	Estimate          float64   `json:"estimate_usd"`
	Baseline          float64   `json:"reference_cost_per_success_usd"`
	Measured          float64   `json:"pilot_spend_usd"`
	Served            int       `json:"pilot_completed"`
	Version           string    `json:"version"`
	RunID             string    `json:"run_id"`
	Reference         string    `json:"reference"`
	Candidate         string    `json:"candidate"`
	ReferenceLabel    string    `json:"reference_label"`
	CandidateLabel    string    `json:"candidate_label"`
	ReferenceRevision string    `json:"reference_revision"`
	CandidateRevision string    `json:"candidate_revision"`
	Mode              string    `json:"mode"`
	Percent           int       `json:"percent"`
	ShadowCount       int       `json:"shadow_count"`
	Reason            string    `json:"reason"`
	Expires           time.Time `json:"expires_at"`
	First             int       `json:"first_ms"`
	Total             int       `json:"total_ms"`
	Limit             int       `json:"max_tokens"`
}

func (p *PilotProfile) pause(reason string) {
	p.Mode = "paused"
	p.Percent = 0
	p.Reason = reason
}
func (p *PilotProfile) check(cfg settings) error {
	if p.Version == "" || p.Mode != "shadow" && p.Mode != "pilot" || p.Mode == "shadow" && p.Percent != 0 || p.Mode == "pilot" && p.Percent != 100 && route.NextPercent(p.Percent) == 0 {
		return errors.New("This rollout stage is invalid. Return to the pin.")
	}
	if !time.Now().Before(p.Expires) {
		return errors.New("This evidence expired. Compare a fresh holdout.")
	}
	if cfg.Pinned != p.Reference {
		return errors.New("Pin the tested reference before enabling this profile.")
	}
	for _, pair := range [][2]string{{p.Reference, p.ReferenceRevision}, {p.Candidate, p.CandidateRevision}} {
		found := false
		for _, m := range cfg.Models {
			if m.ID != pair[0] {
				continue
			}
			found = m.Verified && m.Revision == pair[1] && m.Protocol == "chat" && (!cfg.LocalOnly || m.Local) && !m.NeedsKey
		}
		if !found {
			return errors.New("A deployment, credential or policy changed. Check both tested models.")
		}
	}
	return nil
}
func (cfg *settings) checkProfile() {
	if old := cfg.Experiment; old != nil && old.Mode != "paused" {
		if err := old.check(*cfg); err != nil {
			next := *old
			next.pause(err.Error())
			cfg.Experiment = &next
		}
	}
}

// Keep deployment seals private. A provider credential supplied through
// the environment can change across restarts without a settings revision.
// Caller holds the settings lock or is initializing a new gateway.
func (g *Gateway) validateProfile(p *PilotProfile, cfg settings) error {
	if err := p.check(cfg); err != nil {
		return err
	}
	var seals [2]string
	err := g.store.db.QueryRow("SELECT baseline,alternative FROM approved_models WHERE run=? AND NOT EXISTS (SELECT 1 FROM frozen_runs WHERE run=?)", p.RunID, p.RunID).Scan(&seals[0], &seals[1])
	if err != nil {
		return errors.New("This report is unavailable or paused after a guardrail failure. Test a fresh holdout.")
	}
	for i, id := range []string{p.Reference, p.Candidate} {
		for _, m := range cfg.Models {
			if m.ID != id {
				continue
			}
			sel := selection{model: m}
			sel.target.Key = g.store.secret(m)
			if g.selectionSeal(sel) != seals[i] {
				return errors.New("A connection or credential changed since this comparison. Test a fresh holdout.")
			}
		}
	}
	return nil
}

func (g *Gateway) setProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID   string `json:"id"`
		Mode string `json:"mode"`
	}
	if !bind(w, r, &in) {
		return
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	current := cfg.Experiment
	reject := func(message string) { problem(w, 409, "profile_blocked", message) }
	switch in.Mode {
	case "off":
		if current == nil || in.ID != current.RunID {
			reject("Refresh the active profile before returning to the pin.")
			return
		}
		cfg.Experiment = nil
	case "shadow":
		if current != nil {
			reject("Return to the pin before approving another profile.")
			return
		}
		if n, err := s.pending(in.ID); err != nil || n != 0 {
			reject("Wait for the last monitored requests to finish before restarting this report.")
			return
		}
		report, err := g.lab.report(in.ID)
		if err != nil || report.Suite != "holdout" || report.Status != "complete" || len(report.Models) != 2 || len(report.Rows) != report.Calls || !report.Eligible || report.Finished == nil {
			reject("Only a complete, qualified invoice holdout can start shadow mode.")
			return
		}
		ref, alt := report.Models[0], report.Models[1]
		scores := route.Evaluate(report.Rows, ref.ID, true, report.Cost)
		if len(scores) != 2 || scores[1].ID != alt.ID || !scores[1].Eligible || ref.Local && !alt.Local {
			reject("Matched evidence is missing or insufficient.")
			return
		}
		p := &PilotProfile{Version: token("pilot_")[:19], RunID: in.ID, Reference: ref.ID, Candidate: alt.ID, ReferenceLabel: ref.Label, CandidateLabel: alt.Label, ReferenceRevision: ref.Revision, CandidateRevision: alt.Revision, Mode: "shadow", Expires: report.Finished.Add(evidenceLife), First: report.First, Total: report.Total, Limit: report.Limit, Reason: "Forecast only. The reference answers every task."}
		if err := g.validateProfile(p, cfg); err != nil {
			reject(err.Error())
			return
		}
		example := extract.Tasks()[0]
		p.Example = example.Messages[0].Content
		p.Origin = ref.Origin
		p.CandidateOrigin = alt.Origin
		p.Baseline = *scores[0].PerSuccessUSD
		for _, m := range cfg.Models {
			if m.ID == ref.ID {
				amount, _, ok := testCharge(m, example, p.Limit)
				if !ok {
					reject("The test request cannot be priced safely.")
					return
				}
				p.Estimate = float64(amount) / 1e9
			}
		}
		cfg.Experiment = p
	case "pilot":
		if current == nil || current.RunID != in.ID || current.Mode != "shadow" || current.ShadowCount < 1 {
			reject("First approve shadow mode and complete a matching invoice request on the reference.")
			return
		}
		if n, err := s.pending(current.RunID); err != nil || n != 0 {
			reject("Wait for the remaining shadow requests to finish.")
			return
		}
		if err := g.validateProfile(current, cfg); err != nil {
			reject(err.Error())
			return
		}
		next := *current
		next.Mode = "pilot"
		next.Percent = 1
		next.Reason = "1% of matching new invoice tasks can use the qualified deployment."
		cfg.Experiment = &next
	default:
		reject("Choose shadow, pilot or off.")
		return
	}
	if err := s.save(cfg); err != nil {
		problem(w, 500, "storage", err.Error())
		return
	}
	respond(w, object{"ok": true})
}

// Reject extensions to the tested contract, including extra tool definitions,
// instructions, reasoning settings or multiple choices. They stay on the pin.
func matchesInvoiceRequest(r *http.Request, f map[string]json.RawMessage, limit int) bool {
	if r.Header.Get("X-LLMR-Workload") != "invoice" || r.Header.Get("X-LLMR-Task") == "" || r.Header.Get("Session-Id") != "" || r.Header.Get("Thread-Id") != "" || r.Header.Get("X-LLMR-Session") != "" {
		return false
	}
	if len(f) != 5 || string(f["stream"]) != "true" || string(f["model"]) != "\"auto\"" {
		return false
	}
	var maxTokens int
	var opts map[string]json.RawMessage
	var messages []map[string]json.RawMessage
	if json.Unmarshal(f["max_tokens"], &maxTokens) != nil || maxTokens != limit || json.Unmarshal(f["stream_options"], &opts) != nil || len(opts) != 1 || string(opts["include_usage"]) != "true" ||
		json.Unmarshal(f["messages"], &messages) != nil || len(messages) != 1 || len(messages[0]) != 2 || string(messages[0]["role"]) != "\"user\"" {
		return false
	}
	var text string
	return json.Unmarshal(messages[0]["content"], &text) == nil && pilot.MatchesInvoice(text)
}

func (g *Gateway) choosePilot(r *http.Request, fields map[string]json.RawMessage, ref selection) selection {
	if r.Header.Get("X-LLMR-Workload") != "invoice" || ref.model.Protocol != "chat" {
		return ref
	}
	g.store.mu.RLock()
	cfg := g.store.snapshot()
	g.store.mu.RUnlock()
	p := cfg.Experiment
	if p == nil || p.Mode == "paused" || ref.ID != p.Reference || ref.model.Revision != p.ReferenceRevision || !matchesInvoiceRequest(r, fields, p.Limit) {
		return ref
	}
	alt, err := g.selectFor("", p.Candidate)
	if err != nil || alt.model.Revision != p.CandidateRevision {
		return ref
	}
	// Preview admission on the actual bounded shape. This reserves nothing.
	data, _ := json.Marshal(fields)
	sample := newReceipt(alt, true)
	if _, denied := g.admit(r, alt, data, &sample, nil, true); denied != nil {
		ref.Reason = "The qualified deployment is temporarily unavailable. " + denied.detail
		return ref
	}
	ref.pilot = p
	ref.Decision.PilotPercent = p.Percent
	ref.Decision.Workload = "invoice"
	ref.Decision.Experiment = p.Version
	ref.Decision.Expires = &p.Expires
	if p.Mode == "shadow" {
		ref.Decision.Shadow = alt.Label
		ref.Reason = "Forecast only. A qualified invoice alternative is available. The reference remains selected."
		return ref
	}
	if !route.Cohort(p.Version, g.jobs.identity(r), p.Percent) {
		ref.Reason = "This invoice is outside the limited pilot. Keeping the reference."
		return ref
	}
	alt.pilot = p
	alt.Decision.PilotPercent = p.Percent
	alt.Experiment = p.Version
	alt.Workload = "invoice"
	alt.Expires = &p.Expires
	alt.Reason = fmt.Sprintf("Selected for the %d%% invoice pilot. The matched holdout met quality and timing requirements at lower cost per success.", p.Percent)
	return alt
}

// Revalidate after request parsing and just before binding. Rollback takes
// the write lock, so no new jobs can join an old profile after it returns.
func (g *Gateway) admitSelected(r *http.Request, sel selection, body []byte, rec *Receipt, history map[string]string, preview bool) (*lease, *denial) {
	p := sel.pilot
	if p == nil {
		return g.admit(r, sel, body, rec, history, preview)
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	active := cfg.Experiment
	if active == nil || active.Version != p.Version || active.Mode != p.Mode || active.Percent != p.Percent {
		return nil, blocked("profile_changed", "The invoice profile changed before dispatch. Review the route and try again.")
	}
	if sel.target.Key != s.secret(sel.model) {
		return nil, blocked("profile_changed", "The connection credential changed before dispatch. Review the rollout.")
	}
	if err := g.validateProfile(active, cfg); err != nil {
		paused := *active
		paused.pause(err.Error())
		cfg.Experiment = &paused
		if !preview && s.save(cfg) != nil {
			s.pauseInMemory(active.RunID)
		}
		return nil, blocked("profile_changed", err.Error())
	}
	// Record an unresolved admission before dispatch. A restarted gateway
	// quarantines the run if it cannot establish the outcome of any such job.
	if !preview {
		if _, err := s.db.Exec("INSERT INTO pilot_pending(id,run) VALUES(?,?)", rec.ID, p.RunID); err != nil {
			return nil, storageFailure
		}
	}
	v, d := g.admit(r, sel, body, rec, history, preview)
	if d != nil && !preview {
		if _, err := s.db.Exec("DELETE FROM pilot_pending WHERE id=?", rec.ID); err != nil {
			s.pauseInMemory(p.RunID)
			return nil, storageFailure
		}
	}
	return v, d
}

func (g *Gateway) observePilot(sel selection, rec Receipt, audit *gradeSink, sample bool, inputUnits int, finish string) {
	p := sel.pilot
	if p == nil {
		return
	}
	reason := ""
	_, schema := extract.InvoiceTask("", "validation", json.RawMessage(audit.text.String()))
	switch {
	case rec.Status != "completed":
		reason = "A monitored request failed. Inspect Activity before retesting."
	case rec.FirstMS <= 0 || rec.FirstMS > float64(p.First) || rec.TotalMS > float64(p.Total):
		reason = "A monitored response missed a deadline. The pilot is paused."
	case audit.invalid || schema != nil || finish != "stop":
		reason = "The invoice response did not satisfy the tested output contract. Inspect the model before retesting."
	case sample && extract.Tasks()[0].Grade(audit.text.String()) != nil:
		reason = "The synthetic invoice failed the independent field check. Automatic routing is paused."
	case rec.Cost == nil || rec.Output > p.Limit || rec.Input > inputUnits:
		reason = "Usage was missing or exceeded the tested limit. Check the provider."
	}
	g.finishPilot(sel, rec, reason)
}

func (g *Gateway) sample(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Version string `json:"version"`
	}
	if !bind(w, r, &req) {
		return
	}
	g.store.mu.RLock()
	p := g.store.snapshot().Experiment
	g.store.mu.RUnlock()
	if p == nil || p.Mode != "shadow" || p.Version != req.Version {
		problem(w, 409, "profile_changed", "Refresh the shadow profile before testing.")
		return
	}
	r = r.Clone(r.Context())
	r.Header = http.Header{}
	r.Header.Set("X-LLMR-Task", token("sample_"))
	r.Header.Set("X-LLMR-Workload", "invoice")
	r.Header.Set("X-LLMR-Expected-Model", p.Reference)
	r.Header.Set("X-LLMR-Profile-Version", p.Version)
	r.Body = io.NopCloser(bytes.NewReader(testBody(extract.Tasks()[0], p.Limit)))
	output := &sampleSink{sink: sink{http.Header{}}}
	g.chat(output, r)
	g.store.mu.RLock()
	fresh := g.store.snapshot().Experiment
	g.store.mu.RUnlock()
	if output.status != 200 || fresh == nil || fresh.Version != p.Version || fresh.Mode != "shadow" || fresh.ShadowCount <= p.ShadowCount {
		msg := "Unable to complete the shadow check. Inspect the latest decision and the provider quota."
		if fresh != nil && fresh.Mode == "paused" {
			msg = fresh.Reason
		}
		problem(w, 409, "sample_failed", msg)
		return
	}
	respond(w, object{"ok": true})
}

type sampleSink struct {
	sink
	status int
}

func (s *sampleSink) WriteHeader(status int) { s.status = status }

type auditWriter struct {
	http.ResponseWriter
	audit *gradeSink
}

func (w auditWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w auditWriter) Write(frame []byte) (int, error) {
	_, _ = w.audit.Write(frame)
	return w.ResponseWriter.Write(frame)
}
