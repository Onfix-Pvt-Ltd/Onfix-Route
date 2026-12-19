package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"llmr.local/internal/codingtools"
)

// A session capability identifies the run, a turn number identifies its
// live terminal. Never reuse an input queue across providers.
type agentControl struct {
	owner, project string
	cancel         context.CancelFunc
	turn           int
	input          chan codingtools.NativeInput
	resume         chan struct{}
}

func (g *Gateway) agentInput(w http.ResponseWriter, r *http.Request, owner string) {
	var e struct {
		nativeEvent
		Turn int
	}
	if !projectFields(w, r, &e) {
		return
	}
	s := &g.studio
	s.mu.Lock()
	live := s.agents[e.Session]
	if live == nil || live.owner != owner || live.project != e.ID {
		s.mu.Unlock()
		problem(w, 409, "agent_closed", "This run is no longer active. Check the saved work before starting again.")
		return
	}
	empty := e.Cols == 0 && e.Rows == 0 && e.Data == ""
	ok := false
	switch {
	case e.Type == "stop" && empty && e.Turn == 0:
		live.cancel()
		ok = true
	case e.Turn != live.turn || e.Turn <= 0:
	case e.Type == "continue" && empty && live.resume != nil:
		close(live.resume)
		live.resume = nil
		ok = true
	case live.input != nil && ((e.Type == "resize" && e.Data == "" && codingtools.ValidSize(e.Cols, e.Rows)) ||
		(e.Type == "input" && e.Cols == 0 && e.Rows == 0 && len(e.Data) > 0 && len(e.Data) <= 8192)):
		select {
		case live.input <- codingtools.NativeInput{Data: e.Data, Cols: e.Cols, Rows: e.Rows}:
			ok = true
		default:
			live.cancel()
		}
	}
	s.mu.Unlock()
	if !ok {
		problem(w, 409, "agent_input", "That control is unavailable for this turn. Check the current agent.")
		return
	}
	respond(w, object{"ok": true})
}

type turnPacket struct {
	activity      string
	output        []byte
	ready, picked bool
}

func (g *Gateway) streamAgents(ctx context.Context, cancel context.CancelFunc, w http.ResponseWriter, r *http.Request, a *studioReview, valid func() bool, cols, rows int) {
	s := &g.studio
	live := &agentControl{owner: a.owner, project: a.project, cancel: cancel}
	key := token("live_")
	s.mu.Lock()
	if s.agents == nil {
		s.agents = make(map[string]*agentControl)
	}
	s.agents[key] = live
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.agents, key); s.mu.Unlock() }()
	plan := a.agents
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	ctl := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	send := func(row object) bool {
		if !g.sessionActive(a.owner) {
			return false
		}
		_ = ctl.SetWriteDeadline(time.Now().Add(8 * time.Second))
		defer ctl.SetWriteDeadline(time.Time{})
		if enc.Encode(row) != nil || ctl.Flush() != nil {
			cancel()
			return false
		}
		return true
	}
	if !send(object{"session": key}) {
		return
	}
	finish := func() {}
	if a.project != "" {
		finish = g.trackTask(ctx, a)
	}
	defer finish()
	end := func(state, msg string) {
		finish()
		send(object{"result": state, "message": msg})
	}
	interrupted := func() {
		switch {
		case plan.epoch.Err() != nil:
			end("stopped", "Hosted access changed. No further handoffs will run.")
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			end("timeout", "The 30-minute limit was reached. Check saved changes.")
		case ctx.Err() != nil:
			end("stopped", "Stopped. Completed work stays on disk.")
		default:
			end("stopped", "The project, branch or session changed. Review saved changes before starting again.")
		}
	}
	pulse := time.NewTicker(5 * time.Second)
	defer pulse.Stop()
	var reports []string
	steps := plan.steps[:]
	if a.mixed != nil {
		steps = make([]agentStep, len(a.mixed.steps))
		for i, s := range a.mixed.steps {
			steps[i] = agentStep{s.Tool, s.Phase}
		}
	}
	for i, step := range steps {
		turn := i + 1
		if !valid() {
			interrupted()
			return
		}
		if !send(object{"turn": turn, "tool": step.Tool, "phase": step.Phase}) {
			return
		}
		var brief string
		if a.mixed != nil {
			brief = a.mixed.brief(i, reports)
		} else {
			brief = plan.brief(i, reports)
		}
		summary, err := g.singleAgent(ctx, r, a, live, step, turn, cols, rows, brief, valid, send, pulse.C)
		if !valid() {
			interrupted()
			return
		}
		if err != nil {
			if details := codingtools.ProjectDiagnostic(err); details != "" {
				finish()
				send(object{"result": "failed", "message": err.Error(), "diagnostic": "Turn " + strconv.Itoa(turn) + " · " + step.Phase + "\n" + details})
				return
			}
			end("failed", err.Error())
			return
		}
		summary = strings.TrimSpace(summary)
		if !validAgentText(summary) {
			end("failed", "The handoff was empty, too long or contained sensitive text. It was not shared.")
			return
		}
		reports = append(reports, summary)
		finished, issue := turn == len(steps), ""
		if a.mixed != nil {
			finished, issue = mixedDecision(a.mixed.steps[i], summary, turn < len(steps))
		}
		pause := plan.Pause && !finished
		var resume chan struct{}
		if pause {
			resume = make(chan struct{})
			s.mu.Lock()
			live.resume = resume
			s.mu.Unlock()
		}
		if !send(object{"report": turn, "summary": summary, "waiting": pause}) {
			return
		}
		if issue != "" {
			end("blocked", issue)
			return
		}
		if finished {
			break
		}
		if pause {
		wait:
			for {
				select {
				case <-ctx.Done():
					interrupted()
					return
				case <-pulse.C:
					if !valid() {
						interrupted()
						return
					}
					if !send(object{"alive": true}) {
						return
					}
				case <-resume:
					break wait
				}
			}
		}
	}
	if a.mixed != nil {
		end("complete", "Team finished. Check the final report and any saved changes.")
		return
	}
	end("complete", "All three reports received. Check the final recommendation and any saved changes.")
}

func (g *Gateway) singleAgent(ctx context.Context, r *http.Request, a *studioReview, live *agentControl, step agentStep, turn, cols, rows int, brief string, valid func() bool, send func(object) bool, pulse <-chan time.Time) (string, error) {
	child, stop := context.WithCancel(ctx)
	queue := make(chan turnPacket, 16)
	done := make(chan struct{})
	input := make(chan codingtools.NativeInput, 32)
	emit := func(chunk turnPacket) {
		select {
		case queue <- chunk:
		case <-child.Done():
		}
	}
	stream := codingtools.NativeIO{Cols: cols, Rows: rows, Input: input, Ready: func() { emit(turnPacket{ready: true}) }, Output: func(data []byte) { emit(turnPacket{output: data}) }}
	g.studio.mu.Lock()
	live.turn = turn
	g.studio.mu.Unlock()
	var result string
	var err error
	runner := g.projects.agentTurn
	connected := a.agents.Connected
	if a.mixed != nil {
		connected = connected && !a.mixed.steps[turn-1].Local
		runner = g.mixedTurn(r, a, turn-1, func(activity string) { emit(turnPacket{activity: activity}) })
	}
	go func() {
		defer close(done)
		defer close(queue)
		result, err = runner(child, a.path, step, brief, connected, valid, stream, func() { emit(turnPacket{picked: true}) })
	}()
	defer func() {
		g.studio.mu.Lock()
		live.input = nil
		g.studio.mu.Unlock()
		stop()
		<-done
	}()
	var initial [][]byte
	ready, picked := false, false
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-pulse:
			if !valid() || !send(object{"alive": true}) {
				return "", errReview
			}
		case packet, ok := <-queue:
			if !ok {
				if err != nil {
					return "", err
				}
				if !ready || !picked {
					return "", errors.New("The agent closed before picking up the task.")
				}
				return result, nil
			}
			switch {
			case packet.ready:
				if ready || !valid() {
					return "", errReview
				}
				ready = true
				if connected {
					g.studio.mu.Lock()
					live.input = input
					g.studio.mu.Unlock()
				}
				if !send(object{"ready": turn}) {
					return "", errReview
				}
				for _, data := range initial {
					if !send(object{"output": data}) {
						return "", errReview
					}
				}
				initial = nil
			case packet.picked:
				if !ready || picked || !valid() {
					return "", errReview
				}
				picked = true
				if !send(object{"picked": turn}) {
					return "", errReview
				}
			case packet.activity != "":
				if !picked || !send(object{"activity": packet.activity}) {
					return "", errReview
				}
			case !connected || len(packet.output) > 16384:
				return "", errors.New("Unexpected native output. The task was stopped.")
			case !ready:
				if len(initial) >= 16 {
					return "", errors.New("The terminal could not initialize.")
				}
				initial = append(initial, packet.output)
			case !send(object{"output": packet.output}):
				return "", errReview
			}
		}
	}
}
