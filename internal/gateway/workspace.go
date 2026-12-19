package gateway

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	"llmr.local/pkg/route"
)

type workspaceItem struct {
	ID          string       `json:"id"`
	Provider    string       `json:"provider"`
	Model       string       `json:"model"`
	Label       string       `json:"label"`
	Protocol    string       `json:"protocol"`
	Status      string       `json:"status"`
	Detail      string       `json:"detail,omitempty"`
	Favorite    bool         `json:"favorite"`
	Local       bool         `json:"local"`
	Fresh       bool         `json:"fresh"`
	Revision    string       `json:"revision"`
	Destination string       `json:"destination"`
	Health      *modelHealth `json:"health,omitempty"`
}
type providerInput struct {
	Provider string `json:"provider"`
	Secret   string `json:"secret"`
	Remember bool   `json:"remember"`
	Auto     bool   `json:"auto"`
}

func (g *Gateway) workspaceHandlers() {
	mux := g.mux
	mux.HandleFunc("GET /admin/workspace", g.workspaceState)
	mux.HandleFunc("POST /admin/workspace/connect", g.workspaceConnect)
	mux.HandleFunc("POST /admin/workspace/refresh", g.workspaceConnect)
	mux.HandleFunc("POST /admin/workspace/disconnect", g.workspaceDisconnect)
	mux.HandleFunc("POST /admin/workspace/favorite", g.workspacePick)
	mux.HandleFunc("POST /admin/workspace/add", g.workspacePick)
	mux.HandleFunc("POST /admin/workspace/signin", g.workspaceSignIn)
	mux.HandleFunc("POST /admin/workspace/welcome", g.acknowledgePlan)
	mux.HandleFunc("POST /admin/workspace/cancel", g.workspaceSignIn)
	mux.HandleFunc("GET /auth/callback", g.workspaceCallback)
	mux.HandleFunc("POST /admin/workspace/send", g.workspaceSend)
	mux.HandleFunc("POST /admin/workspace/check", g.workspaceCheck)
}

func origin(base string) string {
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return ""
}
func (s *store) workspaceItems() []workspaceItem {
	cfg := s.snapshot()
	now := time.Now().UTC()
	items := []workspaceItem{}
	for _, m := range cfg.Models {
		p := "saved"
		if m.Kind == "demo" {
			p = "demo"
		}
		v := workspaceItem{ID: m.ID, Provider: p, Local: m.Local, Model: m.Model, Label: m.Label, Protocol: m.Protocol, Revision: m.Revision, Favorite: s.space.Favorites[m.ID], Destination: origin(m.BaseURL), Status: "ready"}
		switch {
		case !m.Local && cfg.LocalOnly:
			v.Status, v.Detail = "blocked", "Local only is on."
		case m.NeedsKey:
			v.Status, v.Detail = "blocked", "Reconnect the credential in Models."
		case !m.Verified:
			v.Status, v.Detail = "blocked", "Verify this saved connection in Models."
		}
		items = append(items, v)
	}
	for _, name := range []string{"chatgpt", "openai", "anthropic", "gemini", "ollama", "lmstudio", "llamacpp"} {
		a := s.space.Accounts[name]
		if a == nil {
			continue
		}
		spec := providers[name]
		for _, e := range a.Catalog {
			id := a.id(e)
			v := workspaceItem{ID: id, Provider: name, Model: e.Model, Label: e.Label, Protocol: e.Protocol, Local: spec.local, Revision: a.Revision, Favorite: s.space.Favorites[id], Fresh: e.Fresh, Status: "discovered", Detail: e.Detail, Destination: origin(spec.base)}
			v.applyHealth(a, e, cfg.LocalOnly, now)
			items = append(items, v)
		}
	}
	return items
}
func (g *Gateway) workspaceState(w http.ResponseWriter, r *http.Request) {
	s := g.store
	s.mu.Lock()
	ws := &s.space
	if ws.pending != nil && time.Now().After(ws.pending.deadline) {
		ws.pending = nil
		ws.loginError = "Sign-in expired. Start again."
	}
	accounts := []object{}
	for _, name := range []string{"chatgpt", "openai", "anthropic", "gemini", "ollama", "lmstudio", "llamacpp"} {
		if a := ws.Accounts[name]; a != nil {
			count := 0
			for _, e := range a.Catalog {
				if !e.Missing {
					count++
				}
			}
			accounts = append(accounts, object{"provider": name, "remember": a.Remember, "updated": a.Updated, "auto": a.Auto, "error": a.problem, "count": count})
		}
	}
	items := s.workspaceItems()
	for i := range items {
		m := &items[i]
		if m.Health == nil || !m.Health.CanCheck {
			continue
		}
		if ws.checking[m.ID] {
			m.Health.CanCheck = false
			continue
		}
		if ws.checks[m.ID] == "" {
			ws.checks[m.ID] = token("check_")[:28]
		}
		m.Health.CheckID = ws.checks[m.ID]
	}
	out := object{"vault": vaultSupported, "accounts": accounts, "models": items, "local_only": s.cfg.LocalOnly,
		"login": ws.loginView()}
	s.mu.Unlock()
	respond(w, out)
}
func wsFail(w http.ResponseWriter, err error) { problem(w, 409, "workspace", err.Error()) }
func wsOK(w http.ResponseWriter)              { respond(w, object{"ok": true}) }

func (g *Gateway) workspaceConnect(w http.ResponseWriter, r *http.Request) {
	var in providerInput
	if !bind(w, r, &in) {
		return
	}
	if err := g.syncProvider(r.Context(), in, strings.HasSuffix(r.URL.Path, "/refresh")); err != nil {
		wsFail(w, err)
		return
	}
	wsOK(w)
}

var changedAccount = errors.New("Connection changed. Refresh and choose the model again.")

func (g *Gateway) syncProvider(parent context.Context, in providerInput, refresh bool) error {
	s := g.store
	name := in.Provider
	spec, ok := providers[name]
	if !ok || (name == "chatgpt" && !refresh) {
		return errors.New("Choose a supported provider or sign in to ChatGPT.")
	}
	if refresh && in.Secret != "" || spec.local && in.Secret != "" {
		return errors.New("This operation does not accept a credential.")
	}
	if !refresh && !spec.local && (!validName(in.Secret, 8192) || strings.Contains(in.Secret, " ")) {
		return errors.New("Enter a provider key without spaces or line breaks.")
	}
	if in.Remember && !spec.local && !vaultSupported {
		return errors.New("Protected storage is unavailable. Connect for this session.")
	}
	if name == "chatgpt" {
		if err := g.ensurePlanToken(parent); err != nil {
			return err
		}
	}
	s.mu.Lock()
	old := s.space.Accounts[name]
	if refresh && old == nil {
		s.mu.Unlock()
		return changedAccount
	}
	if !spec.local && s.cfg.LocalOnly {
		s.mu.Unlock()
		return route.ErrLocal
	}
	if s.space.busy[name] {
		s.mu.Unlock()
		return errors.New("Provider connection in progress. Try again shortly.")
	}
	s.space.busy[name] = true
	epoch := g.hostedCtx
	a := account{Provider: name, Revision: token("account_")[:24], Auto: in.Auto, Remember: in.Remember && !spec.local, credential: credential{Key: in.Secret}}
	if refresh {
		a = *old
	}
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.space.busy, name); s.mu.Unlock() }()
	sel := selection{}
	if !spec.local {
		sel.epoch = epoch
	}
	ctx, cancel := sel.context(parent, 20*time.Second)
	defer cancel()
	list, err := g.catalog(ctx, name, a.credential.Key)
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.space.Accounts[name]
	if current != old && (current == nil || old == nil || current.Revision != old.Revision) || (!spec.local && (epoch.Err() != nil || s.cfg.LocalOnly)) {
		return changedAccount
	}
	// A reply may have completed while the catalog was in flight. Preserve
	// its evidence and the latest credential for this exact account.
	if refresh {
		a = *current
	}
	if err != nil {
		if refresh {
			copy := a
			copy.problem = err.Error()
			s.space.Accounts[name] = &copy
		}
		return err
	}
	if ctx.Err() != nil {
		return errors.New("Refresh canceled.")
	}
	a.Catalog = reconcile(a.Catalog, list)
	a.Updated = time.Now().UTC()
	a.problem = ""
	if err := s.saveAccount(name, &a); err != nil {
		return err
	}
	if refresh {
		// An open confirmation must never apply to a changed catalog contract.
		for _, row := range current.Catalog {
			delete(s.space.checks, current.id(row))
		}
	}
	return nil
}

func (g *Gateway) workspaceDisconnect(w http.ResponseWriter, r *http.Request) {
	var in struct{ Provider string }
	if !bind(w, r, &in) {
		return
	}
	s := g.store
	s.mu.Lock()
	a := s.space.Accounts[in.Provider]
	if a == nil || s.space.busy[in.Provider] {
		s.mu.Unlock()
		wsFail(w, changedAccount)
		return
	}
	epoch := g.hostedCtx
	remote := !s.cfg.LocalOnly
	err := s.saveAccount(in.Provider, nil)
	if err == nil && in.Provider == "chatgpt" {
		s.space.pending = nil
		s.space.loginError = ""
	}
	s.mu.Unlock()
	if err != nil {
		wsFail(w, err)
		return
	}
	if in.Provider == "chatgpt" && a.credential.Refresh != "" {
		if !remote || !g.revokePlan(r.Context(), epoch, a.credential) {
			respond(w, object{"ok": true, "warning": "Disconnected locally. Remote revocation unconfirmed. Remove LLMR in ChatGPT settings."})
			return
		}
	}
	wsOK(w)
}

func (g *Gateway) workspacePick(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID, Revision string }
	if !bind(w, r, &in) {
		return
	}
	s := g.store
	s.mu.Lock()
	var picked workspaceItem
	for _, v := range s.workspaceItems() {
		if v.ID == in.ID {
			picked = v
			break
		}
	}
	if picked.ID == "" {
		s.mu.Unlock()
		wsFail(w, changedAccount)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/favorite") {
		ws := s.space
		ws.Favorites = maps.Clone(ws.Favorites)
		if ws.Favorites[in.ID] {
			delete(ws.Favorites, in.ID)
		} else {
			ws.Favorites[in.ID] = true
		}
		err := s.saveWorkspace(ws)
		s.mu.Unlock()
		if err != nil {
			wsFail(w, err)
			return
		}
		wsOK(w)
		return
	}
	s.mu.Unlock()
	spec, ok := providers[picked.Provider]
	if !ok || picked.Provider == "chatgpt" || picked.Revision != in.Revision || picked.Status == "blocked" || picked.Status == "unavailable" {
		wsFail(w, errors.New("Choose an available API or local model. ChatGPT plan access stays in this workspace."))
		return
	}
	input := ModelInput{Kind: picked.Provider, Model: picked.Model, Label: picked.Label, Protocol: picked.Protocol, BaseURL: spec.base}
	if !spec.local {
		input.connection = picked.Revision
	}
	if _, err := s.put(input); err != nil {
		wsFail(w, err)
		return
	}
	wsOK(w)
}
