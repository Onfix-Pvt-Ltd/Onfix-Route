package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/collab"
)

// A native review stores a fixed launch choice. Neither the task nor terminal
// traffic goes into workspace history, the model gateway or an inference log.
type nativeSelection struct{ target, workflow string }
type nativePreview struct {
	ID, Mode, Task, Workflow string
	ClaudeRole               string `json:"claude_role"`
	CodexRole                string `json:"codex_role"`
}
type nativeControl struct {
	owner, project string
	input          chan codingtools.NativeInput
	cancel         context.CancelFunc
}
type nativeEvent struct {
	ID, Session, Type, Data string
	Cols, Rows              int
}

func selectNative(in nativePreview) (*nativeSelection, string, error) {
	bad := errors.New("Choose Auto with two specialties, or Team with a collaboration workflow.")
	if strings.TrimSpace(in.Task) == "" || utf8.RuneCountInString(in.Task) > 2000 {
		return nil, "", errors.New("Enter a task of up to 2,000 characters.")
	}
	switch in.Mode {
	case "auto":
		if in.Workflow != "" || !collab.ValidRole(in.ClaudeRole) || !collab.ValidRole(in.CodexRole) {
			return nil, "", bad
		}
		candidates := []collab.Candidate{{ID: "claude", Role: in.ClaudeRole}, {ID: "codex", Role: in.CodexRole}}
		decision, err := collab.Select(in.Task, "", candidates)
		if err != nil {
			return nil, "", bad
		}
		reason := strings.ReplaceAll(decision.Reason, " ui ", " UI ")
		if in.ClaudeRole == in.CodexRole || (decision.Task != in.ClaudeRole && decision.Task != in.CodexRole && in.ClaudeRole != "general" && in.CodexRole != "general") {
			reason = "Both specialties ranked equally. Claude Code is first in this pair."
		}
		return &nativeSelection{target: candidates[decision.Lead].ID}, reason, nil
	case "team":
		if in.ClaudeRole != "" || in.CodexRole != "" {
			return nil, "", bad
		}
		var reason string
		switch in.Workflow {
		case "review":
			reason = "Claude Code leads implementation and asks Codex for a read-only review."
		case "challenge":
			reason = "Claude Code asks Codex to challenge the plan before changes."
		case "delegate":
			reason = "Claude Code asks for approval before assigning a scoped task to Codex."
		default:
			return nil, "", bad
		}
		return &nativeSelection{target: "claude", workflow: in.Workflow}, reason, nil
	}
	return nil, "", bad
}

// studioRequest has authenticated the dashboard cookie and exact origin.
func (g *Gateway) nativeRequest(w http.ResponseWriter, r *http.Request, owner, op string) {
	d := &g.projects
	switch op {
	case "native-preview":
		var in nativePreview
		if !projectFields(w, r, &in) {
			return
		}
		choice, reason, err := selectNative(in)
		if err != nil {
			problem(w, 400, "native_choice", err.Error())
			return
		}
		p, err := d.folders.Get(in.ID)
		if err != nil {
			studioFail(w, err)
			return
		}
		g.sendReview(w, &studioReview{owner: owner, project: p.ID, path: p.Path, action: "native", native: choice}, object{"target": choice.target, "reason": reason})
	case "native-control":
		var event nativeEvent
		if !projectFields(w, r, &event) {
			return
		}
		g.studio.mu.Lock()
		current := g.studio.native[event.Session]
		g.studio.mu.Unlock()
		if current == nil || current.owner != owner || current.project != event.ID {
			problem(w, 409, "native_closed", "This session has ended. Review the task again to start a new one.")
			return
		}
		noSize := event.Cols == 0 && event.Rows == 0
		switch {
		case event.Type == "stop" && noSize && event.Data == "":
			current.cancel()
		case current.input == nil:
			problem(w, 400, "native_input", "An automatic task accepts only Stop.")
			return
		case event.Type == "input" && noSize && len(event.Data) > 0 && len(event.Data) <= 8192,
			event.Type == "resize" && event.Data == "" && codingtools.ValidSize(event.Cols, event.Rows):
			select {
			case current.input <- codingtools.NativeInput{Data: event.Data, Cols: event.Cols, Rows: event.Rows}:
			default:
				current.cancel()
				problem(w, 409, "native_busy", "The tool stopped accepting input. Start a new session.")
				return
			}
		default:
			problem(w, 400, "native_input", "Invalid session input.")
			return
		}
		respond(w, object{"ok": true})
	case "native-start":
		var in struct {
			ID, Token  string
			Cols, Rows int
		}
		if !projectFields(w, r, &in) {
			return
		}
		if !codingtools.ValidSize(in.Cols, in.Rows) {
			problem(w, 400, "native_size", "Resize the session panel and try again.")
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		a, err := g.studio.take(owner, in.ID, "native", in.Token, cancel)
		if err != nil {
			studioFail(w, err)
			return
		}
		defer g.studio.release(in.ID)
		valid := func() bool {
			if ctx.Err() != nil || !g.sessionActive(owner) {
				return false
			}
			p, err := d.folders.Get(in.ID)
			return err == nil && p.Path == a.path
		}
		if a.native == nil || !valid() {
			studioFail(w, errReview)
			return
		}
		g.streamNative(ctx, cancel, w, a, valid, in.Cols, in.Rows)
	}
}

// One full-duplex local session. The response is the sole output stream.
// Control requires both the session cookie and an unguessable per-run token.
// Closing the stream, losing the project, or signing out stops the child job.
func (g *Gateway) streamNative(ctx context.Context, cancel context.CancelFunc, w http.ResponseWriter, a *studioReview, valid func() bool, cols, rows int) {
	key := token("live_")
	live := &nativeControl{owner: a.owner, project: a.project, input: make(chan codingtools.NativeInput, 32), cancel: cancel}
	type chunk struct {
		data  []byte
		ready bool
	}
	queue := make(chan chunk, 16)
	send := func(c chunk) {
		select {
		case queue <- c:
		case <-ctx.Done():
		}
	}
	stream := codingtools.NativeIO{Cols: cols, Rows: rows, Input: live.input, Output: func(data []byte) { send(chunk{data: data}) }}
	// Only serialize startup checks, never hold a global lock for a session.
	if !g.projects.pairing.TryLock() {
		problem(w, 409, "native_busy", "A subscription check is still in progress. Try again in a moment.")
		return
	}
	finishChanges := g.trackTask(ctx, a)
	defer finishChanges()
	if !valid() {
		g.projects.pairing.Unlock()
		return
	}
	var result error
	go func() {
		defer close(queue)
		unlocked := false
		stream.Ready = func() {
			if !unlocked {
				g.projects.pairing.Unlock()
				unlocked = true
				send(chunk{ready: true})
			}
		}
		result = g.projects.native(ctx, a.path, a.native.target, a.native.workflow, valid, stream)
		if !unlocked {
			g.projects.pairing.Unlock()
		}
	}()
	defer func() {
		g.studio.mu.Lock()
		delete(g.studio.native, key)
		g.studio.mu.Unlock()
		cancel()
		for range queue {
		}
	}()
	controller := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	flush := func(row object) bool {
		_ = controller.SetWriteDeadline(time.Now().Add(8 * time.Second))
		defer controller.SetWriteDeadline(time.Time{})
		return enc.Encode(row) == nil && controller.Flush() == nil
	}
	alive := time.NewTicker(10 * time.Second)
	defer alive.Stop()
	started := false
	var initial [][]byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-alive.C:
			if !valid() || (started && !flush(object{"alive": true})) {
				return
			}
		case row, ok := <-queue:
			if !ok {
				finishChanges()
				if ctx.Err() != nil {
					return
				}
				if !started {
					if result == nil {
						result = errors.New("The session did not start. Check both sign-ins.")
					}
					studioFail(w, result)
				} else if result != nil {
					flush(object{"error": "The tool closed unexpectedly. Check your login and usage limits before restarting."})
				} else {
					flush(object{"ended": true})
				}
				return
			}
			if row.ready {
				if !valid() {
					return
				}
				g.studio.mu.Lock()
				if g.studio.native == nil {
					g.studio.native = make(map[string]*nativeControl)
				}
				g.studio.native[key] = live
				g.studio.mu.Unlock()
				started = true
				w.Header().Set("Content-Type", "application/x-ndjson")
				if !flush(object{"session": key}) {
					return
				}
				for _, b := range initial {
					if !flush(object{"output": b}) {
						return
					}
				}
				initial = nil
			} else if !started {
				// ConPTY can emit its first terminal mode escape before the
				// child is resumed. Never forward this before authorization.
				if len(initial) >= 16 {
					return
				}
				initial = append(initial, row.data)
			} else if !flush(object{"output": row.data}) {
				return
			}
		}
	}
}
