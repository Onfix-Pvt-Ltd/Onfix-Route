package gateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"runtime"
	"sync"
	"time"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/projects"
	"llmr.local/internal/strictjson"
)

// Desktop actions are separate from the inference and gateway launcher APIs.
// Paths never enter a receipt, a provider request or a coding tool argument.
type projectDesk struct {
	agentSetup func(string, bool) error
	agentTurn  agentTurnFunc
	folders    *projects.Store
	status     func(context.Context) []codingtools.Tool
	login      func(string) error
	launch     func(string, string) error
	pairCheck  func(context.Context, string) (codingtools.PairStatus, error)
	pairStart  func(context.Context, string, string, func() bool) error
	native     func(context.Context, string, string, string, func() bool, codingtools.NativeIO) error
	loop       func(context.Context, string, codingtools.LoopPlan, func() bool, func(codingtools.LoopEvent)) codingtools.LoopResult
	pairing    sync.Mutex
	loopCheck  sync.Mutex
	browse     func(context.Context) (string, error)

	dialog, checking, cloning, starting sync.Mutex
	nextStart                           time.Time
}

func (d *projectDesk) init(dir string) {
	d.agentSetup = codingtools.CheckAgentSetup
	d.agentTurn = runAgentTurn
	d.folders = projects.New(dir)
	d.status = codingtools.Status
	d.login = codingtools.Login
	d.launch = codingtools.Launch
	d.pairCheck, d.pairStart = codingtools.CheckPair, codingtools.StartPair
	d.native = codingtools.RunNative
	d.loop = codingtools.RunLoop
	d.browse = pickFolder
}

func (g *Gateway) projectHandlers() {
	// Used only to decide whether a running instance supports the desktop shortcut.
	g.mux.HandleFunc("GET /admin/projects/support", func(w http.ResponseWriter, _ *http.Request) {
		respond(w, object{"projects": true, "editor": true, "collaboration": true, "pairing": true, "embedded": true, "loop": true, "changes": true, "source_control": true, "atlassian": true, "groups": true, "agents": true, "team_chat": true, "mixed_teams": true, "team_files": true})
	})
	g.mux.HandleFunc("GET /admin/projects", g.projectRequest)
	g.mux.HandleFunc("POST /admin/projects/{action}", g.projectRequest)
}

func projectFields(w http.ResponseWriter, r *http.Request, dst any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	data = bytes.TrimSpace(data)
	if err != nil || len(data) == 0 || data[0] != '{' || strictjson.Decode(data, dst) != nil {
		problem(w, 400, "project_input", "Check the project details and try again.")
		return false
	}
	return true
}

func (g *Gateway) projectRequest(w http.ResponseWriter, r *http.Request) {
	if !g.session(r) || (r.Method == http.MethodPost && r.Header.Get("Origin") != g.base) {
		problem(w, 403, "dashboard_required", "Open Projects in your signed-in LLMR dashboard.")
		return
	}
	d := &g.projects
	fail := func(err error) { problem(w, 409, "project", err.Error()) }
	busy := func() { problem(w, 409, "desktop_busy", "This action is already in progress. Try again in a moment.") }
	done := func(err error) {
		if err != nil {
			fail(err)
			return
		}
		respond(w, object{"ok": true})
	}
	saved := func(p projects.Project, err error) {
		if err != nil {
			fail(err)
			return
		}
		respond(w, object{"project": p})
	}
	switch r.PathValue("action") {
	case "":
		list, err := d.folders.List()
		if err != nil {
			fail(err)
			return
		}
		if list == nil {
			list = []projects.Project{}
		}
		respond(w, object{"projects": list, "browse": runtime.GOOS == "windows", "github_sign_in": projects.GitHubSignInAvailable()})
	case "open":
		var in struct{ Path string }
		if projectFields(w, r, &in) {
			saved(d.folders.Open(in.Path))
		}
	case "create":
		var in struct{ Parent, Name string }
		if projectFields(w, r, &in) {
			saved(d.folders.Create(in.Parent, in.Name))
		}
	case "clone":
		var in struct {
			Parent, Repo string
			SignedIn     bool `json:"signed_in"`
		}
		if !projectFields(w, r, &in) {
			return
		}
		if !d.cloning.TryLock() {
			busy()
			return
		}
		defer d.cloning.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		if in.SignedIn {
			saved(d.folders.CloneSignedIn(ctx, in.Parent, in.Repo))
		} else {
			saved(d.folders.Clone(ctx, in.Parent, in.Repo))
		}
	case "entries", "forget":
		var in struct{ ID string }
		if !projectFields(w, r, &in) {
			return
		}
		if r.PathValue("action") == "forget" {
			err := d.folders.Forget(in.ID)
			if err == nil {
				g.studio.revoke("", in.ID)
			}
			done(err)
			return
		}
		p, err := d.folders.Get(in.ID)
		if err != nil {
			fail(err)
			return
		}
		entries, err := d.folders.Entries(in.ID)
		if err != nil {
			fail(err)
			return
		}
		if entries == nil {
			entries = []projects.Entry{}
		}
		respond(w, object{"project": p, "entries": entries})
	case "browse":
		if !projectFields(w, r, &struct{}{}) {
			return
		}
		if !d.dialog.TryLock() {
			busy()
			return
		}
		defer d.dialog.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		path, err := d.browse(ctx)
		if err != nil {
			problem(w, 409, "folder_picker", "Couldn’t open the folder picker. Paste the full folder path instead.")
			return
		}
		respond(w, object{"path": path})
	case "pair-check", "pair-review", "pair-start":
		g.projectPair(w, r)
	case "tools":
		if !projectFields(w, r, &struct{}{}) {
			return
		}
		if !d.checking.TryLock() {
			busy()
			return
		}
		defer d.checking.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		respond(w, object{"tools": d.status(ctx)})
	case "login", "launch":
		var in struct{ Tool, ID string }
		if !projectFields(w, r, &in) {
			return
		}
		login := r.PathValue("action") == "login"
		if (in.Tool != "claude" && in.Tool != "codex") || (login != (in.ID == "")) {
			problem(w, 400, "project_tool", "Choose an installed coding tool and a project for launch.")
			return
		}
		if !d.starting.TryLock() {
			busy()
			return
		}
		defer d.starting.Unlock()
		if time.Now().Before(d.nextStart) {
			busy()
			return
		}
		var err error
		if login {
			err = d.login(in.Tool)
		} else {
			// Resolve the ID again at click time, even if the preview was just visible.
			p, e := d.folders.Get(in.ID)
			if e != nil {
				fail(e)
				return
			}
			err = d.launch(in.Tool, p.Path)
		}
		if err == nil {
			d.nextStart = time.Now().Add(time.Second)
		}
		done(err)
	default:
		problem(w, 404, "project_action", "Unknown project action.")
	}
}
