package gateway

import (
	"net/http"
	"strings"
	"time"
)

// Codex receives neither the administrator credential nor the reusable app key.
// Launch keys live only in this gateway process and are removed on CLI exit.
const launchIdle = 12 * time.Hour

func (g *Gateway) authorizeCodex(r *http.Request) bool {
	key := bearer(r)
	if !strings.HasPrefix(key, "launch_") {
		return false
	}
	switch r.URL.Path {
	case "/v1/responses":
		if r.Method != "POST" || g.jobs.identity(r) == "" {
			return false
		}
	case "/v1/models":
		if r.Method != "GET" {
			return false
		}
	default:
		return false
	}
	g.launchesMu.Lock()
	defer g.launchesMu.Unlock()
	now := time.Now()
	if !now.Before(g.launches[key]) {
		return false
	}
	g.launches[key] = now.Add(launchIdle)
	return true
}

func (g *Gateway) launchKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if !bind(w, r, &req) {
		return
	}
	sel, err := g.selectRoute("")
	profile := g.profile.Status(err == nil && sel.model.Protocol == "responses")
	if !profile.Connected || !profile.Current || !profile.Ready || req.ID != sel.ID {
		problem(w, 409, "profile_changed", "The Codex profile or pin changed. Run llmr codex status and review it before launching.")
		return
	}
	now := time.Now()
	g.launchesMu.Lock()
	for k, expiry := range g.launches {
		if !now.Before(expiry) {
			delete(g.launches, k)
		}
	}
	if len(g.launches) >= 64 {
		g.launchesMu.Unlock()
		problem(w, 429, "launch_limit", "Close an existing Codex process before launching another.")
		return
	}
	key := token("launch_")
	g.launches[key] = now.Add(launchIdle)
	g.launchesMu.Unlock()
	respond(w, object{"key": key})
}

func (g *Gateway) releaseKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if !bind(w, r, &in) {
		return
	}
	g.launchesMu.Lock()
	delete(g.launches, in.Key)
	g.launchesMu.Unlock()
	respond(w, object{"ok": true})
}
