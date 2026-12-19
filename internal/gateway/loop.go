package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/terminal"
)

type loopPreview struct {
	ID, Mode, Task, Lead, Check string
	ClaudeRole                  string `json:"claude_role"`
	CodexRole                   string `json:"codex_role"`
	Rounds                      int
}

func planLoop(in loopPreview) (*codingtools.LoopPlan, string, error) {
	if in.Rounds < 1 || in.Rounds > codingtools.MaxRounds {
		return nil, "", errors.New("Choose between one and four rounds.")
	}
	if strings.TrimSpace(in.Task) == "" || utf8.RuneCountInString(in.Task) > 2000 || strings.ContainsFunc(in.Task, func(ch rune) bool {
		return unicode.Is(unicode.Bidi_Control, ch) || unicode.IsControl(ch) && ch != '\n' && ch != '\t'
	}) {
		return nil, "", errors.New("Enter a task of up to 2,000 visible characters.")
	}
	if in.Check != "" && (terminal.Validate(in.Check) != nil || utf8.RuneCountInString(in.Check) > 500 || strings.ContainsFunc(in.Check, func(ch rune) bool { return reviewControl(ch) || unicode.IsControl(ch) })) {
		return nil, "", errors.New("Use one visible line of up to 500 characters for your project check.")
	}
	p := &codingtools.LoopPlan{Task: in.Task, Lead: in.Lead, Rounds: in.Rounds, Check: in.Check}
	if in.Mode == "team" && in.CodexRole == "" && in.ClaudeRole == "" && (p.Lead == "codex" || p.Lead == "claude") {
		return p, "You chose the implementer. The other tool reviews each round independently.", nil
	}
	if in.Mode == "auto" && in.Lead == "" {
		target, why, err := selectNative(nativePreview{Task: in.Task, Mode: "auto", ClaudeRole: in.ClaudeRole, CodexRole: in.CodexRole})
		if err != nil {
			return nil, "", err
		}
		p.Lead = target.target
		return p, why, nil
	}
	return nil, "", errors.New("Choose specialties for Auto or an implementer for Team.")
}

// Only a reviewed task can start. The stream never accepts stdin, a prompt,
// program, check, round limit or role substitution from a running task.
func (g *Gateway) loopRequest(w http.ResponseWriter, r *http.Request, owner, op string) {
	d := &g.projects
	switch op {
	case "loop-check":
		var in struct{ ID string }
		if !projectFields(w, r, &in) {
			return
		}
		project, err := d.folders.Get(in.ID)
		if err != nil {
			studioFail(w, err)
			return
		}
		if !d.loopCheck.TryLock() {
			problem(w, 409, "loop_busy", "An account check is running. Refresh in a moment.")
			return
		}
		defer d.loopCheck.Unlock()
		status, err := codingtools.CheckLoop(r.Context(), project.Path)
		if err != nil {
			studioFail(w, err)
			return
		}
		respond(w, status)
	case "loop-preview":
		var in loopPreview
		if !projectFields(w, r, &in) {
			return
		}
		plan, why, err := planLoop(in)
		if err != nil {
			problem(w, 400, "loop_choice", err.Error())
			return
		}
		project, err := d.folders.Get(in.ID)
		if err != nil {
			studioFail(w, err)
			return
		}
		g.sendReview(w, &studioReview{owner: owner, project: project.ID, path: project.Path, action: "loop", loop: plan},
			object{"target": plan.Lead, "reviewer": plan.Reviewer(), "reason": why, "rounds": plan.Rounds, "check": plan.Check})
	case "loop-start":
		var in struct{ ID, Token string }
		if !projectFields(w, r, &in) {
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		a, err := g.studio.take(owner, in.ID, "loop", in.Token, cancel)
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
		if a.loop == nil || !valid() {
			studioFail(w, errReview)
			return
		}
		g.streamLoop(ctx, cancel, w, a, valid)
	}
}

func (g *Gateway) streamLoop(ctx context.Context, cancel context.CancelFunc, w http.ResponseWriter, a *studioReview, valid func() bool) {
	key := token("live_")
	g.studio.mu.Lock()
	if g.studio.native == nil {
		g.studio.native = make(map[string]*nativeControl)
	}
	g.studio.native[key] = &nativeControl{owner: a.owner, project: a.project, cancel: cancel}
	g.studio.mu.Unlock()
	defer func() {
		g.studio.mu.Lock()
		delete(g.studio.native, key)
		g.studio.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "application/x-ndjson")
	ctl := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	flush := func(row object) bool {
		_ = ctl.SetWriteDeadline(time.Now().Add(8 * time.Second))
		defer ctl.SetWriteDeadline(time.Time{})
		return enc.Encode(row) == nil && ctl.Flush() == nil
	}
	if !flush(object{"session": key}) {
		return
	}
	finishChanges := g.trackTask(ctx, a)
	defer finishChanges()
	if !valid() {
		return
	}
	// Acknowledge each transition before starting another action. Losing
	// the reader cancels the child and the project stays reserved until exit.
	updates := make(chan codingtools.LoopEvent)
	ack := make(chan struct{})
	emit := func(e codingtools.LoopEvent) {
		select {
		case updates <- e:
		case <-ctx.Done():
			return
		}
		select {
		case <-ack:
		case <-ctx.Done():
		}
	}
	done := make(chan struct{})
	var outcome codingtools.LoopResult
	go func() {
		defer close(done)
		outcome = g.projects.loop(ctx, a.path, *a.loop, valid, emit)
	}()
	defer func() { cancel(); <-done }()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !valid() || !flush(object{"alive": true}) {
				return
			}
		case progress := <-updates:
			if !valid() || !flush(object{"progress": progress}) {
				return
			}
			select {
			case ack <- struct{}{}:
			case <-ctx.Done():
				return
			}
		case <-done:
			finishChanges()
			if valid() {
				flush(object{"result": outcome})
			}
			return
		}
	}
}
