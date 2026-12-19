package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
)

// One revocable writer per rollout. Only a hash of the random bearer is
// persisted. Never expose this internal struct in a status response.
type graderGrant struct {
	ID, Digest, Evaluator string
	Locked                bool
}

var evaluatorName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidEvaluatorVersion accepts bounded, printable version labels on the wire.
func ValidEvaluatorVersion(s string) bool { return evaluatorName.MatchString(s) }

func graderDigest(key string) string {
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:])
}

func (a graderGrant) matches(key string) bool {
	return a.ID != "" && strings.HasPrefix(key, "grade_") && matches(a.Digest, graderDigest(key))
}

func (g *Gateway) outcomeHandlers() {
	g.mux.HandleFunc("POST /llmr/v1/outcomes", g.reportOutcome)
	g.mux.HandleFunc("GET /admin/outcomes", g.outcomeStatus)
	g.mux.HandleFunc("POST /admin/outcomes/issue", g.issueGrader)
	g.mux.HandleFunc("POST /admin/outcomes/revoke", g.revokeGrader)
}

func staleGrant(w http.ResponseWriter) {
	problem(w, 409, "grant_changed", "The rollout or grader key changed. Refresh Outcomes before trying again.")
}

func (g *Gateway) issueGrader(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Profile   string `json:"profile_version"`
		Grant     string `json:"grant_id"`
		Evaluator string `json:"evaluator_version"`
	}
	if !bind(w, r, &in) {
		return
	}
	if !ValidEvaluatorVersion(in.Evaluator) {
		problem(w, 400, "invalid_evaluator", "Use a version such as invoice-v1 with up to 64 letters, numbers, dots, underscores or hyphens. Start with a letter or number.")
		return
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	p := cfg.Experiment
	j := s.progress.clone()
	if p == nil || p.Mode != "pilot" || p.Version != in.Profile || j.stage(p) == nil || in.Grant != j.Grader.ID {
		staleGrant(w)
		return
	}
	if err := g.validateProfile(p, cfg); err != nil {
		problem(w, 409, "profile_blocked", err.Error())
		return
	}
	if j.Grader.Locked && j.Grader.Evaluator != in.Evaluator {
		problem(w, 409, "evaluator_locked", "Use the same evaluator version throughout a rollout. A different grader needs a fresh activation.")
		return
	}
	key := token("grade_")
	j.Grader = graderGrant{ID: token("grant_")[:22], Digest: graderDigest(key), Evaluator: in.Evaluator, Locked: j.Grader.Locked}
	if err := s.commit(cfg, j, nil); err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	respond(w, object{"key": key, "grant_id": j.Grader.ID, "evaluator_version": in.Evaluator, "profile_version": p.Version})
}

func (g *Gateway) revokeGrader(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Profile string `json:"profile_version"`
		Grant   string `json:"grant_id"`
	}
	if !bind(w, r, &in) {
		return
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	j := s.progress.clone()
	if cfg.Experiment == nil || cfg.Experiment.Version != in.Profile || in.Grant == "" || j.Grader.ID != in.Grant {
		staleGrant(w)
		return
	}
	j.Grader.ID, j.Grader.Digest = "", ""
	if !j.Grader.Locked {
		j.Grader.Evaluator = ""
	}
	if err := s.commit(cfg, j, nil); err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	respond(w, object{"ok": true})
}
