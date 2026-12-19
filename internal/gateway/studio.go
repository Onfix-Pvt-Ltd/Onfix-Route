package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/projects"
	"llmr.local/internal/strictjson"
	"llmr.local/internal/terminal"
)

// A review is a one-shot capability for a single immutable operation. The
// browser can send back its token, never a new payload on the commit route.
type studioReview struct {
	mixed                  *mixedPlan
	agents                 *agentPlan
	git                    *gitPlan
	loop                   *codingtools.LoopPlan
	native                 *nativeSelection
	task                   *codingTask
	owner, project, action string
	path, revision, text   string
	parentIdentity         string
	expires                time.Time
	timer                  *time.Timer
}
type studioRun struct {
	owner  string
	cancel context.CancelFunc
}
type studioDesk struct {
	agents  map[string]*agentControl
	changes changeBook
	native  map[string]*nativeControl
	mu      sync.Mutex
	reviews map[string]*studioReview
	running map[string]studioRun
}

func (s *studioDesk) issue(a *studioReview) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reviews == nil {
		s.reviews = make(map[string]*studioReview)
	}
	if len(s.reviews) >= 32 {
		return ""
	}
	id := token("review_")
	a.expires = time.Now().Add(5 * time.Minute)
	a.timer = time.AfterFunc(time.Until(a.expires), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.reviews, id)
	})
	s.reviews[id] = a
	return id
}

func (s *studioDesk) revoke(owner, project string) {
	s.changes.revoke(owner, project)
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.reviews {
		if (owner == "" || a.owner == owner) && (project == "" || a.project == project) {
			a.timer.Stop()
			delete(s.reviews, id)
		}
	}
	for id, job := range s.running {
		if (owner == "" || job.owner == owner) && (project == "" || id == project) {
			job.cancel()
		}
	}
}

var errReview = errors.New("This review is no longer valid. Review the change or command again.")
var errActive = errors.New("A command or save is already in progress for this project. Wait for it to finish and review again.")

// Reserve the project for one commit at a time. A second tab cannot run a
// command against the same folder in the middle of applying a reviewed file.
func (s *studioDesk) take(owner, project, action, id string, cancel context.CancelFunc) (*studioReview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.reviews[id]
	if a == nil || a.owner != owner || a.project != project || (action != "reject" && a.action != action) {
		return nil, errReview
	}
	delete(s.reviews, id)
	a.timer.Stop()
	if time.Now().After(a.expires) {
		return nil, errReview
	}
	if action == "reject" {
		return a, nil
	}
	if err := s.reserveLocked(owner, project, cancel); err != nil {
		return nil, err
	}
	return a, nil
}

func (s *studioDesk) reserveLocked(owner, project string, cancel context.CancelFunc) error {
	if _, busy := s.running[project]; busy || len(s.running) >= 4 {
		return errActive
	}
	if s.running == nil {
		s.running = make(map[string]studioRun)
	}
	s.running[project] = studioRun{owner, cancel}
	return nil
}

func (s *studioDesk) release(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, id)
}

func studioShell() string {
	if runtime.GOOS == "windows" {
		return "PowerShell"
	}
	return "sh"
}

func (g *Gateway) studioInfo(w http.ResponseWriter, r *http.Request) {
	if !g.session(r) {
		problem(w, 403, "dashboard_required", "Open the editor in your signed-in dashboard.")
		return
	}
	respond(w, object{"shell": studioShell()})
}

func studioFail(w http.ResponseWriter, err error) {
	code := "editor"
	switch {
	case errors.Is(err, projects.ErrRevision):
		code = "stale_file"
	case errors.Is(err, errReview):
		code = "expired_review"
	case errors.Is(err, errActive):
		code = "busy"
	}
	problem(w, 409, code, err.Error())
}

func (g *Gateway) studioRequest(w http.ResponseWriter, r *http.Request) {
	c, e := r.Cookie(g.cookieName())
	if e != nil || !g.sessionActive(c.Value) || r.Header.Get("Origin") != g.base {
		problem(w, 403, "dashboard_required", "Open the editor in your signed-in dashboard.")
		return
	}
	act := r.PathValue("action")
	folders := g.projects.folders
	switch act {
	case "team-vision":
		g.teamVision(w,r)
	case "mixed-plan", "mixed-start":
		g.mixedRequest(w, r, c.Value, act)
	case "agents-preview", "agents-start", "agents-control":
		g.agentRequest(w, r, c.Value, act)
	case "git-status", "git-diff", "git-index", "git-preview", "git-apply":
		g.gitRequest(w, r, c.Value, act)
	case "atlassian-status", "atlassian-connect", "atlassian-search", "atlassian-read", "atlassian-disconnect":
		g.atlassianRequest(w, r, c.Value, act)
	case "changes", "change-diff":
		g.changeRequest(w, r, c.Value, act)
	case "loop-check", "loop-preview", "loop-start":
		g.loopRequest(w, r, c.Value, act)
	case "native-preview", "native-start", "native-control":
		g.nativeRequest(w, r, c.Value, act)
	case "plan", "team-plan":
		g.previewCodingTask(w, r, c.Value)
	case "list", "read":
		var in struct{ ID, Path string }
		if !projectFields(w, r, &in) {
			return
		}
		if act == "read" {
			doc, err := folders.ReadFile(in.ID, in.Path)
			if err != nil {
				studioFail(w, err)
				return
			}
			respond(w, doc)
		} else {
			rows, err := folders.Browse(in.ID, in.Path)
			if err != nil {
				studioFail(w, err)
				return
			}
			if rows == nil {
				rows = []projects.Entry{}
			}
			respond(w, object{"entries": rows})
		}
	case "preview":
		var in struct {
			ID, Path       string
			Revision, Text *string
		}
		// Allow JSON escaping, but let the filesystem layer enforce the
		// smaller limit on actual document bytes. Missing text is not a delete.
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 6*projects.MaxDocumentBytes+(32<<10)))
		if err != nil || strictjson.Decode(data, &in) != nil || in.Revision == nil || in.Text == nil || len(in.ID) > 128 || len(*in.Revision) > 128 {
			problem(w, 400, "editor_input", "Provide the project, file, revision and proposed text.")
			return
		}
		text := strings.ReplaceAll(*in.Text, "\r\n", "\n")
		if strings.ContainsRune(text, '\r') {
			problem(w, 400, "editor_input", "Use standard line breaks in the proposed text.")
			return
		}
		parent, err := folders.EditParentIdentity(in.ID, in.Path)
		if err != nil {
			studioFail(w, err)
			return
		}
		before, err := folders.CheckEdit(in.ID, in.Path, *in.Revision, text)
		if err != nil {
			studioFail(w, err)
			return
		}
		if before.Revision != "" && before.Text == text {
			problem(w, 409, "unchanged", "No changes to review.")
			return
		}
		preview, err := reviewDiff(before.Text, text)
		if err != nil {
			studioFail(w, err)
			return
		}
		a := &studioReview{owner: c.Value, project: in.ID, action: "apply", path: in.Path, revision: *in.Revision, text: text, parentIdentity: parent}
		preview["path"] = in.Path
		g.sendReview(w, a, preview)
	case "command":
		var in struct{ ID, Command string }
		if !projectFields(w, r, &in) {
			return
		}
		p, err := folders.Get(in.ID)
		if err != nil {
			studioFail(w, err)
			return
		}
		if err := terminal.Validate(in.Command); err != nil {
			studioFail(w, err)
			return
		}
		if strings.ContainsFunc(in.Command, func(r rune) bool {
			return reviewControl(r) || (unicode.IsControl(r) && r != '\n' && r != '\t')
		}) {
			problem(w, 400, "command_input", "Remove invisible control characters from the command.")
			return
		}
		a := &studioReview{owner: c.Value, project: in.ID, action: "run", path: p.Path, text: in.Command}
		g.sendReview(w, a, object{"folder": p.Path, "shell": studioShell(), "command": in.Command})
	case "run", "apply", "reject", "collaborate", "team-send":
		var in struct{ ID, Token string }
		if !projectFields(w, r, &in) {
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		a, err := g.studio.take(c.Value, in.ID, act, in.Token, cancel)
		if err != nil {
			studioFail(w, err)
			return
		}
		if act == "reject" {
			respond(w, object{"ok": true})
			return
		}
		defer g.studio.release(in.ID)
		if !g.sessionActive(c.Value) || ctx.Err() != nil {
			studioFail(w, errReview)
			return
		}
		if act == "team-send" {
			g.runCodingTask(w, r.WithContext(ctx), a)
			return
		}
		if act == "apply" {
			saved, err := folders.SaveReviewed(in.ID, a.path, a.revision, a.text, a.parentIdentity)
			if err != nil {
				studioFail(w, err)
				return
			}
			respond(w, saved)
			return
		}
		p, err := folders.Get(in.ID)
		if err != nil {
			studioFail(w, err)
			return
		}
		if p.Path != a.path {
			studioFail(w, errReview)
			return
		}
		if act == "collaborate" {
			g.runCodingTask(w, r.WithContext(ctx), a)
			return
		}
		streamTerminal(ctx, w, p.Path, a.text)
	default:
		problem(w, 404, "studio_action", "Unknown editor action.")
	}
}

func (g *Gateway) sendReview(w http.ResponseWriter, a *studioReview, data object) {
	key := g.studio.issue(a)
	if key == "" {
		problem(w, 429, "busy", "Too many open reviews. Close a review or wait five minutes.")
		return
	}
	data["token"] = key
	respond(w, data)
}

// One NDJSON stream per confirmed command. No status/output endpoint, disk
// transcript, model submission or receipt. Disconnect cancels the process.
func streamTerminal(parent context.Context, w http.ResponseWriter, dir, command string) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	ctl := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	flush := func(obj object) bool {
		_ = ctl.SetWriteDeadline(time.Now().Add(8 * time.Second))
		if enc.Encode(obj) != nil || ctl.Flush() != nil {
			cancel()
			return false
		}
		_ = ctl.SetWriteDeadline(time.Time{})
		return true
	}
	if !flush(object{"started": true}) {
		return
	}
	// Keep the child pipe draining independently of slow browser reads.
	chunks := make(chan string, 16)
	done := make(chan terminal.Result, 1)
	go func() {
		result := terminal.Run(ctx, dir, command, func(part string) {
			select {
			case chunks <- part:
			case <-ctx.Done():
			}
		})
		close(chunks)
		done <- result
	}()
	var batch bytes.Buffer
	for part := range chunks {
		batch.WriteString(part)
		if ctx.Err() == nil && (len(chunks) == 0 || batch.Len() >= 8192) {
			flush(object{"output": batch.String()})
			batch.Reset()
		}
	}
	result := <-done
	if ctx.Err() == nil {
		flush(object{"result": result})
	}
}
