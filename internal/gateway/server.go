// Package gateway serves one authenticated loopback gateway per state directory.
package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"llmr.local/internal/codex"
	"llmr.local/internal/connect"
	"llmr.local/internal/githubpr"
	"llmr.local/ui"
)

type Gateway struct {
	groups            groupDesk
	github            githubpr.Client
	atlas             map[string]*atlasSession
	newAtlas          atlasFactory
	studio            studioDesk
	projects          projectDesk
	practice          practiceManager
	claudeCommand     string
	claudeKeys        map[string]claudeGrant
	quotas            quotaBook
	lab               *laboratory
	profile           *codex.Profile
	launchesMu        sync.Mutex
	launches          map[string]time.Time
	jobs              *ledger
	store             *store
	base, host, admin string
	local, hosted     *http.Client
	hostedCtx         context.Context
	cancelHosted      context.CancelFunc
	mux               *http.ServeMux
	sessions          map[string]time.Time
	sessionsMu        sync.Mutex
	inflight          chan struct{}
}

func token(prefix string) string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b[:])
}

func Open(dir, addr string) (*Gateway, error) {
	h, p, err := net.SplitHostPort(addr)
	if err != nil || h != "127.0.0.1" || p == "" {
		return nil, errors.New("gateway must bind 127.0.0.1")
	}
	s, err := openStore(dir)
	if err != nil {
		return nil, err
	}
	if err := s.openWorkspace(); err != nil {
		s.db.Close()
		return nil, err
	}
	g := &Gateway{store: s, host: addr, base: "http://" + addr, admin: token("admin_"), mux: http.NewServeMux(),
		local: providerClient(true), hosted: providerClient(false), sessions: map[string]time.Time{}, inflight: make(chan struct{}, 32)}
	g.hostedCtx, g.cancelHosted = context.WithCancel(context.Background())
	g.launches = make(map[string]time.Time)
	g.claudeCommand = connect.LaunchCommand(dir, "claude")
	g.claudeKeys = map[string]claudeGrant{}
	g.profile = codex.New(dir, g.base)
	g.jobs, err = newLedger(s)
	if err == nil {
		g.lab, err = newLab(s)
	}
	if p := s.cfg.Experiment; err == nil && p != nil && p.Mode != "paused" {
		cfg := s.snapshot()
		if invalid := g.validateProfile(p, cfg); invalid != nil {
			paused := *p
			paused.pause(invalid.Error())
			cfg.Experiment = &paused
		} else if p.Mode == "pilot" && s.progress.stage(p) == nil && (p.Percent != 1 || s.progress.Version != "") {
			paused := *p
			paused.pause("Rollout evidence is inconsistent. Return to the pin before starting over.")
			cfg.Experiment = &paused
		}
		if cfg.Experiment.Mode == "paused" || s.progress.Version != p.Version {
			err = s.save(cfg)
		}
	}
	if err != nil {
		g.Close()
		return nil, err
	}
	g.projects.init(dir)
	g.groups.init()
	g.handlers()
	return g, nil
}

func (g *Gateway) AdminToken() string { return g.admin }
func (g *Gateway) Close() error {
	g.sessionsMu.Lock()
	for owner := range g.groups.sessions {
		g.dropGroupsLocked(owner)
	}
	for owner := range g.atlas {
		g.disconnectAtlasLocked(owner)
	}
	g.sessionsMu.Unlock()
	g.studio.revoke("", "")
	g.practice.close()
	if g.lab != nil {
		g.lab.close()
	}
	g.cancelHosted()
	g.local.CloseIdleConnections()
	g.hosted.CloseIdleConnections()
	return g.store.db.Close()
}

type object = map[string]any

func respond(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(data)
}
func problem(w http.ResponseWriter, status int, code, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	respond(w, object{"error": object{"code": code, "message": text, "type": "gateway_error"}})
}
func bind(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		problem(w, 400, "invalid_request", "Check the request fields and try again.")
		return false
	}
	return true
}
func matches(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
func bearer(r *http.Request) string {
	v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return v
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; connect-src 'self'; img-src 'self' data:")
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	if r.Host != g.host || !net.ParseIP(h).IsLoopback() || r.URL.RawPath != "" ||
		(r.Header.Get("Origin") != "" && r.Header.Get("Origin") != g.base) || r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.URL.Path != "/" && !(r.Method == http.MethodGet && r.URL.Path == "/auth/callback") {
		problem(w, 403, "forbidden", "Open the dashboard using the exact loopback address printed by LLMR.")
		return
	}
	if r.Method == http.MethodPost {
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media != "application/json" {
			problem(w, 415, "invalid_content_type", "Send application/json.")
			return
		}
	}
	if strings.HasPrefix(r.URL.Path, "/v1/") || r.URL.Path == "/llmr/v1/plan" {
		if r.URL.Path == "/v1/messages" || r.URL.Path == "/v1/messages/count_tokens" {
			g.messages(w, r)
			return
		}
		if !matches(bearer(r), g.store.key) && !g.authorizeCodex(r) {
			problem(w, 401, "invalid_api_key", "Use the gateway key from Connect app.")
			return
		}
	} else if strings.HasPrefix(r.URL.Path, "/admin/") && r.URL.Path != "/admin/login" {
		if !matches(bearer(r), g.admin) && !g.session(r) {
			problem(w, 401, "sign_in", "Sign in using the admin link from your terminal.")
			return
		}
	}
	g.mux.ServeHTTP(w, r)
}

// Cookies are shared across ports. Distinguish concurrent local instances.
func (g *Gateway) cookieName() string {
	_, port, _ := net.SplitHostPort(g.host)
	return "llmr_session_" + port
}

func (g *Gateway) session(r *http.Request) bool {
	c, err := r.Cookie(g.cookieName())
	if err != nil {
		return false
	}
	return g.sessionActive(c.Value)
}

func (g *Gateway) sessionActive(value string) bool {
	g.sessionsMu.Lock()
	defer g.sessionsMu.Unlock()
	return time.Now().Before(g.sessions[value])
}

func (g *Gateway) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  string `json:"token"`
		Resume bool   `json:"resume"`
	}
	if !bind(w, r, &in) {
		return
	}
	if !matches(strings.TrimSpace(in.Token), g.admin) {
		problem(w, 401, "sign_in", "This token is invalid. Run llmr login to get a current link.")
		return
	}
	// A second desktop shortcut shares the browser cookie with other tabs.
	// Keep the existing session and its original expiry after verifying both.
	if in.Resume && r.Header.Get("Origin") == g.base && g.session(r) {
		respond(w, object{"ok": true})
		return
	}
	id := token("s_")
	g.sessionsMu.Lock()
	for k, v := range g.sessions {
		if time.Now().After(v) {
			g.disconnectAtlasLocked(k)
			g.dropGroupsLocked(k)
			delete(g.sessions, k)
		}
	}
	if len(g.sessions) >= 32 {
		for k := range g.sessions {
			g.disconnectAtlasLocked(k)
			g.dropGroupsLocked(k)
			delete(g.sessions, k)
			break
		}
	}
	g.sessions[id] = time.Now().Add(8 * time.Hour)
	g.sessionsMu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: g.cookieName(), Value: id, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/admin/", MaxAge: 8 * 3600})
	respond(w, object{"ok": true})
}

func (g *Gateway) handlers() {
	mux := g.mux
	mux.HandleFunc("GET /admin/studio/info", g.studioInfo)
	mux.HandleFunc("POST /admin/studio/{action}", g.studioRequest)
	g.projectHandlers()
	g.workspaceHandlers()
	g.groupHandlers()
	g.testHandlers()
	mux.HandleFunc("GET /admin/practice", g.practice.handle)
	mux.HandleFunc("POST /admin/practice", g.practice.handle)
	g.rolloutHandlers()
	g.outcomeHandlers()
	mux.HandleFunc("POST /admin/login", g.login)
	mux.HandleFunc("POST /admin/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(g.cookieName()); err == nil {
			g.sessionsMu.Lock()
			g.disconnectAtlasLocked(c.Value)
			g.dropGroupsLocked(c.Value)
			delete(g.sessions, c.Value)
			g.sessionsMu.Unlock()
			g.studio.revoke(c.Value, "")
		}
		http.SetCookie(w, &http.Cookie{Name: g.cookieName(), HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/admin/", MaxAge: -1})
		respond(w, object{"ok": true})
	})
	mux.HandleFunc("GET /admin/state", func(w http.ResponseWriter, r *http.Request) {
		g.store.mu.RLock()
		s := g.store.snapshot()
		g.store.mu.RUnlock()
		rows, err := g.store.receipts()
		if err != nil {
			problem(w, 500, "storage", "Unable to read local activity.")
			return
		}
		sessions, err := g.jobs.list()
		if err != nil {
			problem(w, 500, "storage", "Unable to read session activity.")
			return
		}
		sel, e := g.selectRoute("")
		respond(w, State{Claude: g.claudeStatus(s), Quotas: g.quotas.list(s), Codex: g.profile.Status(e == nil && sel.model.Protocol == "responses"), Sessions: sessions, settings: s, Base: g.base + "/v1", Undo: s.Previous != nil, UndoTarget: s.previousTarget(), Receipts: rows})
	})
	mux.HandleFunc("GET /admin/key", func(w http.ResponseWriter, r *http.Request) { respond(w, object{"key": g.store.key}) })
	mux.HandleFunc("POST /admin/clear", func(w http.ResponseWriter, r *http.Request) {
		if _, err := g.store.db.Exec("DELETE FROM receipts"); err != nil {
			problem(w, 500, "storage", "Unable to clear activity.")
			return
		}
		respond(w, object{"ok": true})
	})
	discovery := func(w http.ResponseWriter, r *http.Request) {
		names, err := discoverRuntime(r.Context(), g.local, r.URL.Query().Get("kind"))
		if err != nil {
			problem(w, 502, "discovery", err.Error())
			return
		}
		respond(w, object{"models": names})
	}
	mux.HandleFunc("POST /admin/discover", discovery)
	mux.HandleFunc("GET /admin/discover", discovery)
	mux.HandleFunc("POST /admin/claude/{action}", g.claudeAction)
	mux.HandleFunc("POST /admin/messages", g.messages)
	mux.HandleFunc("POST /admin/models", g.adminModel)
	mux.HandleFunc("POST /admin/verify", g.verify)
	for _, action := range []string{"pin", "undo", "policy", "delete"} {
		mux.HandleFunc("POST /admin/"+action, func(w http.ResponseWriter, r *http.Request) {
			var change struct {
				ID    string `json:"id"`
				Local *bool  `json:"local_only"`
			}
			if !bind(w, r, &change) {
				return
			}
			if err := g.change(action, change.ID, change.Local); err != nil {
				problem(w, 409, "cannot_change", err.Error())
				return
			}
			respond(w, object{"ok": true})
		})
	}
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		sel, err := g.selectRoute("")
		data := []object{}
		if err == nil {
			data = append(data, object{"object": "model", "id": "auto", "owned_by": "llmr", "created": 0, "llmr_protocol": sel.model.Protocol, "llmr_simulated": sel.Demo})
		}
		respond(w, object{"object": "list", "data": data})
	})
	mux.HandleFunc("POST /admin/chat", g.chat)
	mux.HandleFunc("POST /v1/responses", g.chat)
	mux.HandleFunc("POST /admin/responses", g.chat)
	mux.HandleFunc("GET /v1/responses", func(w http.ResponseWriter, r *http.Request) {
		problem(w, 405, "http_only", "Use POST /v1/responses over HTTP with replayed input. WebSockets are disabled.")
	})
	mux.HandleFunc("POST /admin/codex/{action}", g.codexAction)
	mux.HandleFunc("POST /admin/codex/launch", g.launchKey)
	mux.HandleFunc("POST /admin/codex/release", g.releaseKey)
	mux.HandleFunc("POST /admin/sessions/end", g.end)
	mux.HandleFunc("POST /admin/preview", g.chat)
	mux.HandleFunc("POST /v1/chat/completions", g.chat)
	mux.HandleFunc("POST /llmr/v1/plan", g.chat)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		_, ext, ok := strings.Cut(name, ".")
		if !ok || strings.Contains(name, "/") || !(ext == "html" || ext == "css" || ext == "js" || ext == "svg") {
			http.NotFound(w, r)
			return
		}
		b, err := ui.Files.ReadFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if name == "index.html" || name == "team-terminal.html" {
			// Allow only the terminal renderer's per-document style elements.
			nonce := token("")
			b = bytes.Replace(b, []byte("<head>"), []byte(`<head><meta id="llmr-style" nonce="`+nonce+`">`), 1)
			const policy = "Content-Security-Policy"
			w.Header().Set(policy, w.Header().Get(policy)+"; style-src 'self' 'nonce-"+nonce+"'")
		}
		w.Header().Set("Content-Type", map[string]string{"html": "text/html; charset=utf-8", "css": "text/css; charset=utf-8", "js": "text/javascript; charset=utf-8", "svg": "image/svg+xml"}[ext])
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Write(b)
	})
}
