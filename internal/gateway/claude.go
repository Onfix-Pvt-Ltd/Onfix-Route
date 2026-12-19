package gateway

import (
	"errors"
	"net/http"
	"os/exec"
	"time"

	"llmr.local/pkg/route"
)

// Claude's saved choice is independent from the application and Codex pin.
// Only an expiring, Messages-only launch credential resolves to this choice.
type ClaudeStatus struct {
	ID        string `json:"id"`
	Installed bool   `json:"installed"`
	Connected bool   `json:"connected"`
	Ready     bool   `json:"ready"`
	Current   bool   `json:"current"`
	Message   string `json:"message"`
	Launch    string `json:"launch_command"`
}
type claudeGrant struct {
	ID, Revision string
	Expires      time.Time
}

func (g *Gateway) claudeStatus(cfg settings) ClaudeStatus {
	_, err := exec.LookPath("claude")
	p := ClaudeStatus{ID: cfg.ClaudeID, Installed: err == nil, Connected: cfg.ClaudeID != "", Launch: g.claudeCommand}
	for _, m := range cfg.Models {
		if m.Protocol != "messages" || !m.Verified || m.NeedsKey || cfg.LocalOnly && !m.Local {
			continue
		}
		if m.ID == p.ID && m.Revision == cfg.ClaudeRevision {
			p.Current = true
		}
		if !p.Connected || p.Current {
			p.Ready = true
		}
	}
	switch {
	case !p.Installed:
		p.Message = "Install Claude Code and check that claude is on your PATH."
	case p.Connected && !p.Current:
		p.Message = "The selected connection changed or is unavailable. Review its credentials, verification and local policy, then reconnect."
	case p.Current:
		p.Message = "Launch Claude Code from your project with the command below."
	case !p.Ready:
		p.Message = "Add and verify a Messages connection to get started."
	default:
		p.Message = "Choose a verified Messages model for Claude Code. Your application pin stays in place."
	}
	return p
}

func approvedMessages(cfg settings, id string) (route.Model, error) {
	for _, m := range cfg.Models {
		if m.ID == id && m.Protocol == "messages" && m.Verified && !m.NeedsKey && (!cfg.LocalOnly || m.Local) {
			return m, nil
		}
	}
	return route.Model{}, errors.New("Select a verified Messages connection allowed by the current policy.")
}

func (g *Gateway) claudeAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if !bind(w, r, &in) {
		return
	}
	action := r.PathValue("action")
	switch action {
	case "release":
		g.launchesMu.Lock()
		delete(g.claudeKeys, in.Key)
		g.launchesMu.Unlock()
		respond(w, object{"ok": true})
		return
	case "check":
		sel, err := g.selectFor("", in.ID)
		if in.ID == "" || err != nil || sel.model.Protocol != "messages" {
			problem(w, 409, "not_ready", "Verify a Messages model before checking it.")
			return
		}
		if g.probe(w, r, sel) {
			respond(w, object{"ok": true})
		}
		return
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := s.snapshot()
	switch action {
	case "disconnect":
		if cfg.ClaudeID != in.ID {
			problem(w, 409, "profile_changed", "Refresh the active Claude Code connection before disconnecting.")
			return
		}
		cfg.ClaudeID, cfg.ClaudeRevision = "", ""
	case "connect", "launch":
		m, err := approvedMessages(cfg, in.ID)
		if err != nil {
			problem(w, 409, "not_ready", err.Error())
			return
		}
		if _, err = exec.LookPath("claude"); err != nil {
			problem(w, 409, "missing_cli", "Install Claude Code and restart LLMR from a terminal where claude is on PATH.")
			return
		}
		if action == "launch" {
			if cfg.ClaudeID != m.ID || cfg.ClaudeRevision != m.Revision {
				problem(w, 409, "profile_changed", "Review the Claude Code connection before launching.")
				return
			}
			g.launchesMu.Lock()
			defer g.launchesMu.Unlock()
			now := time.Now()
			for k, grant := range g.claudeKeys {
				if !now.Before(grant.Expires) {
					delete(g.claudeKeys, k)
				}
			}
			if len(g.claudeKeys) >= 64 {
				problem(w, 429, "launch_limit", "Close an existing Claude Code launch before starting another.")
				return
			}
			key := token("claude_")
			g.claudeKeys[key] = claudeGrant{m.ID, m.Revision, now.Add(launchIdle)}
			respond(w, object{"key": key, "model": m.Model, "output_limit": m.OutputLimit})
			return
		}
		cfg.ClaudeID, cfg.ClaudeRevision = m.ID, m.Revision
	default:
		http.NotFound(w, r)
		return
	}
	if err := s.save(cfg); err != nil {
		problem(w, 500, "storage", err.Error())
		return
	}
	g.revokeClaude()
	respond(w, object{"ok": true})
}

func (g *Gateway) revokeClaude() {
	g.launchesMu.Lock()
	defer g.launchesMu.Unlock()
	clear(g.claudeKeys)
}

func (g *Gateway) claudeGrant(key string) (claudeGrant, bool) {
	g.launchesMu.Lock()
	defer g.launchesMu.Unlock()
	now := time.Now()
	c, ok := g.claudeKeys[key]
	if !ok || !now.Before(c.Expires) {
		return claudeGrant{}, false
	}
	c.Expires = now.Add(launchIdle)
	g.claudeKeys[key] = c
	return c, true
}
