package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"llmr.local/internal/discussion"
)

type groupSubmission struct {
	groupRef
	Text string `json:"text"`
}

type groupRun struct {
	room             *groupRoom
	session          *groupSession
	history, current []discussion.Message
	steps            []discussion.Step
	prompt           string
	skipped          int
}

// Compare and reserve atomically. Replaying a stale tab's message cannot
// spend allowance twice. The client cannot submit a transcript or tool result.
func (g *Gateway) reserveGroup(owner string, in groupSubmission, stop context.CancelFunc) (*groupRun, groupRoom, error) {
	g.sessionsMu.Lock()
	defer g.sessionsMu.Unlock()
	s := g.groups.sessions[owner]
	if s == nil || !time.Now().Before(g.sessions[owner]) {
		return nil, groupRoom{}, errGroupChanged
	}
	if s.stop != nil {
		return nil, groupRoom{}, errors.New("A group is already responding. Wait for it to finish or stop it first.")
	}
	room := s.find(in.groupRef)
	if room == nil {
		return nil, groupRoom{}, errGroupChanged
	}
	steps, err := discussion.Plan(room.Mode, room.Lead, in.Text)
	if err != nil {
		return nil, groupRoom{}, err
	}
	if len(room.Messages)+1+len(steps) > maxRoomMessages {
		return nil, groupRoom{}, errors.New("This chat cannot fit the whole exchange within 60 messages. Start a new group or choose a shorter mode.")
	}
	run := &groupRun{
		session: s, room: room, steps: steps, history: slices.Clone(room.Messages),
		current: []discussion.Message{{Author: "user", Text: in.Text}},
	}
	room.Messages = append(room.Messages, run.current[0])
	room.Running = true
	room.Notice = ""
	room.Version++
	s.stop = stop
	return run, room.snapshot(), nil
}

func (g *Gateway) groupSend(w http.ResponseWriter, r *http.Request, owner string) {
	var in groupSubmission
	if !projectFields(w, r, &in) {
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	g.store.mu.RLock()
	local, epoch := g.store.cfg.LocalOnly, g.hostedCtx
	g.store.mu.RUnlock()
	if local {
		problem(w, 409, "group_local", "Local only is on. Group chat sends the conversation to both hosted subscriptions.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	detach := context.AfterFunc(epoch, cancel)
	defer detach()
	run, initial, err := g.reserveGroup(owner, in, cancel)
	if err != nil {
		problem(w, 409, "group_conflict", err.Error())
		return
	}
	valid := func() bool { return ctx.Err() == nil && epoch.Err() == nil && g.sessionActive(owner) }
	w.Header().Set("Content-Type", "application/x-ndjson")
	ctl := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	send := func(event object) bool {
		if r.Context().Err() != nil || !g.sessionActive(owner) {
			return false
		}
		_ = ctl.SetWriteDeadline(time.Now().Add(8 * time.Second))
		defer ctl.SetWriteDeadline(time.Time{})
		if enc.Encode(event) != nil || ctl.Flush() != nil {
			cancel()
			return false
		}
		return true
	}
	state, notice := "stopped", "The discussion stopped. Completed replies are still here."
	defer func() {
		cancel()
		g.sessionsMu.Lock()
		if g.groups.sessions[owner] != run.session {
			g.sessionsMu.Unlock()
			return
		}
		run.session.stop = nil
		run.room.Running = false
		run.room.Version++
		run.room.Notice = notice
		final := run.room.snapshot()
		g.sessionsMu.Unlock()
		send(object{"type": "end", "state": state, "room": final})
	}()
	stopped := func() {
		switch {
		case epoch.Err() != nil:
			state, notice = "stopped", "Hosted access changed. Check your data policy before sending again."
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			state, notice = "timeout", "The 10-minute discussion limit was reached. No further turns will run."
		}
	}
	for i, step := range run.steps {
		if !valid() {
			stopped()
			return
		}
		run.prompt, run.skipped, err = discussion.Prompt(run.history, run.current, step, initial.CodexRole, initial.ClaudeRole)
		if err != nil {
			state, notice = "failed", err.Error()
			return
		}
		if i == 0 && !send(object{"type": "start", "room": initial, "steps": run.steps, "skipped": run.skipped}) {
			return
		}
		if !send(object{"type": "turn", "index": i + 1, "tool": step.Tool, "phase": step.Phase}) {
			return
		}
		text, err := g.waitGroupReply(ctx, step.Tool, run.prompt, valid, send)
		if !valid() {
			stopped()
			return
		}
		if err != nil {
			// The CLI boundary maps diagnostics to fixed, non-sensitive messages.
			state, notice = "failed", err.Error()
			return
		}
		if !discussion.SafeReply(text) {
			state, notice = "failed", "The reply was empty, too long, or contained sensitive or hidden text. It wasn’t shared."
			return
		}
		message := discussion.Message{Author: step.Tool, Phase: step.Phase, Text: text}
		g.sessionsMu.Lock()
		if ctx.Err() != nil || epoch.Err() != nil || g.groups.sessions[owner] != run.session {
			g.sessionsMu.Unlock()
			stopped()
			return
		}
		run.room.Messages = append(run.room.Messages, message)
		g.sessionsMu.Unlock()
		run.current = append(run.current, message)
		if !send(object{"type": "reply", "index": i + 1, "message": message}) {
			return
		}
	}
	state, notice = "complete", ""
}

// The request owns the child process. Keep the status stream alive while
// a long answer is generated and wait for teardown before releasing the room.
func (g *Gateway) waitGroupReply(ctx context.Context, tool, prompt string, valid func() bool, send func(object) bool) (string, error) {
	sub, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	var text string
	var err error
	go func() {
		defer close(done)
		text, err = g.groups.reply(sub, tool, prompt, valid)
	}()
	pulse := time.NewTicker(5 * time.Second)
	defer pulse.Stop()
	for {
		select {
		case <-done:
			return text, err
		case <-ctx.Done():
			cancel()
			<-done
			return "", ctx.Err()
		case <-pulse.C:
			if !valid() || !send(object{"type": "alive"}) {
				cancel()
				<-done
				return "", context.Canceled
			}
		}
	}
}
