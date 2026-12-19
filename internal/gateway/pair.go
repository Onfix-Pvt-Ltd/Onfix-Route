package gateway

import (
	"context"
	"net/http"
	"time"

	"llmr.local/internal/codingtools"
)

// projectRequest has already checked the dashboard session and exact origin.
// The browser can select a project and a fixed workflow, never a path, command,
// account, model, task, or an environment. Approval cannot be reused.
func (g *Gateway) projectPair(w http.ResponseWriter, r *http.Request) {
	d := &g.projects
	c, err := r.Cookie(g.cookieName())
	if err != nil || !g.sessionActive(c.Value) {
		problem(w, 403, "dashboard_required", "Open Projects in your signed-in dashboard.")
		return
	}
	op := r.PathValue("action")
	var in struct{ ID, Action, Token string }
	if !projectFields(w, r, &in) {
		return
	}
	check := op == "pair-check"
	if in.ID == "" || (check && in.Action != "") || (!check && !codingtools.PairAction(in.Action)) || ((op == "pair-start") != (in.Token != "")) {
		problem(w, 400, "pair_input", "Choose a project and review the pairing action again.")
		return
	}
	p, err := d.folders.Get(in.ID)
	if err != nil {
		studioFail(w, err)
		return
	}
	action := "pair-" + in.Action
	if op == "pair-review" {
		token := g.studio.issue(&studioReview{owner: c.Value, project: p.ID, action: action, path: p.Path})
		if token == "" {
			problem(w, 429, "review_limit", "Too many pending reviews. Close an open review or wait five minutes.")
			return
		}
		respond(w, object{"token": token})
		return
	}
	busy := func() {
		problem(w, 409, "desktop_busy", "Another check or launch is in progress. Try again in a moment.")
	}
	if !d.pairing.TryLock() {
		busy()
		return
	}
	defer d.pairing.Unlock()
	if check {
		result, err := d.pairCheck(r.Context(), p.Path)
		if err != nil {
			studioFail(w, err)
			return
		}
		respond(w, result)
		return
	}
	if !d.starting.TryLock() {
		busy()
		return
	}
	defer d.starting.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	a, err := g.studio.take(c.Value, p.ID, action, in.Token, cancel)
	if err != nil {
		studioFail(w, err)
		return
	}
	defer g.studio.release(p.ID)
	valid := func() bool {
		current, err := d.folders.Get(p.ID)
		return err == nil && current.Path == a.path && g.sessionActive(c.Value) && ctx.Err() == nil
	}
	if !valid() {
		studioFail(w, errReview)
		return
	}
	if time.Now().Before(d.nextStart) {
		busy()
		return
	}
	if err := d.pairStart(ctx, a.path, in.Action, valid); err != nil {
		studioFail(w, err)
		return
	}
	d.nextStart = time.Now().Add(time.Second)
	respond(w, object{"ok": true})
}
