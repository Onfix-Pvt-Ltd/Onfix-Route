package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"llmr.local/internal/collab"
)

// Re-resolve on every step. The reviewed plan contains public identifiers,
// never secrets. It cannot be redirected to the current pin or a new account.
func (g *Gateway) codingTarget(r *http.Request, s codingStep) (selection, *account, error) {
	if err := r.Context().Err(); err != nil {
		return selection{}, nil, err
	}
	if !g.session(r) {
		return selection{}, nil, errReview
	}
	if g.quotas.blockedUntil(s.ID, s.Revision).After(time.Now()) {
		return selection{}, nil, errRateWait
	}
	sel, a, err := g.conversationTarget(r, workspaceRequest{ID: s.ID, Revision: s.Revision})
	if err != nil {
		return selection{}, nil, err
	}
	m := sel.model
	if m.Kind == "chatgpt" || sel.Demo || m.Local != s.Local || m.Model != s.Model || m.Protocol != s.protocol ||
		origin(m.BaseURL) != s.Destination || strings.ToLower(m.GPUGroup) != s.group {
		return selection{}, nil, changedAccount
	}
	sel.Reason = "Approved coding task · " + s.Stage + " · " + s.Role
	return sel, a, nil
}

func (g *Gateway) runCodingTask(w http.ResponseWriter, r *http.Request, a *studioReview) {
	task := a.task
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(task.seconds)*time.Second)
	defer cancel()
	ctx, abort := context.WithCancelCause(ctx)
	defer abort(nil)
	r = r.WithContext(ctx)
	// A known-stale reviewer must not cause a billable draft.
	for _, s := range task.steps {
		if _, _, err := g.codingTarget(r, s); err != nil {
			studioFail(w, err)
			return
		}
		if s.Stage == "draft" && g.quotas.check(s.ID, s.Revision, 0, 2, false) != nil {
			studioFail(w, errRateWait)
			return
		}
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	var mu sync.Mutex
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	emit := func(event object) bool {
		mu.Lock()
		defer mu.Unlock()
		_ = controller.SetWriteDeadline(time.Now().Add(8 * time.Second))
		if encoder.Encode(event) != nil || controller.Flush() != nil {
			cancel()
			return false
		}
		_ = controller.SetWriteDeadline(time.Time{})
		return true
	}
	one := func(index int, draft string, feedback []collab.Feedback) (string, error) {
		s := task.steps[index]
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !emit(object{"index": index, "state": "running"}) {
			return "", context.Canceled
		}
		fail := func(err error) (string, error) {
			// Stop peers immediately on a failed required review. Keep the
			// original reason even when a sibling reports cancellation first.
			abort(err)
			emit(object{"index": index, "state": "failed", "error": err.Error()})
			return "", err
		}
		prompt, err := task.input.Build(s.Stage, s.Role, studioShell(), draft, feedback)
		if err != nil {
			return fail(err)
		}
		if a.action != "team-send" {
			if p, err := g.projects.folders.Get(a.project); err != nil || p.Path != a.path {
				return fail(errReview)
			}
		}
		sel, account, err := g.codingTarget(r, s)
		if err != nil {
			return fail(err)
		}
		turns := []chatTurn{{Role: "user", Content: prompt}}
		pictures := task.vision.For(s.ID)
		if len(pictures) != s.Pixels || s.Pixels > 0 && !sel.model.Local && sel.model.BudgetUSD > 0 {
			return fail(errReview)
		}
		if s.bound != nil {
			actual := codingCost(sel.model, len(teamBody(sel.model, turns, pictures)))
			if actual == nil || *actual > *s.bound {
				return fail(errors.New("The estimated cost changed. Review a new task before sending."))
			}
		}
		answer, denied := g.sendTeamConversation(r, sel, account, turns, false, pictures)
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if denied != nil {
			return fail(errors.New(denied.detail))
		}
		if len(answer.text) > 64<<10 || !collab.SafeTransfer(answer.text) {
			return fail(errors.New("A reply was too large or may contain credentials. It was withheld from the group."))
		}
		if !emit(object{"index": index, "state": "completed", "text": answer.text, "ms": answer.elapsed}) {
			return "", context.Canceled
		}
		return answer.text, nil
	}
	err := executeCodingSteps(ctx, task.steps, one)
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	if err != nil {
		message := err.Error()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			message = "The task reached its time limit."
		}
		emit(object{"done": true, "error": message + " No steps were retried. Started calls may count toward usage."})
		return
	}
	emit(object{"done": true})
}

// Reviewers see the same draft and cannot influence each other. Serialize
// connections that share a GPU, keep independent groups parallel, then give
// the lead all critiques in the reviewed order regardless of arrival order.
func executeCodingSteps(ctx context.Context, steps []codingStep, one func(int, string, []collab.Feedback) (string, error)) error {
	draft, err := one(0, "", nil)
	if err != nil || len(steps) == 1 {
		return err
	}
	reviews := make([]collab.Feedback, len(steps)-2)
	failures := make([]error, len(reviews))
	var groups [][]int
	lanes := map[string]int{}
	for i, s := range steps[1 : len(steps)-1] {
		lane, exists := lanes[s.group]
		if !exists || s.group == "" {
			lane = len(groups)
			lanes[s.group] = lane
			groups = append(groups, nil)
		}
		groups[lane] = append(groups[lane], i)
	}
	var wg sync.WaitGroup
	for _, indexes := range groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, i := range indexes {
				if ctx.Err() != nil {
					return
				}
				text, err := one(i+1, draft, nil)
				if err != nil {
					failures[i] = err
					return
				}
				reviews[i] = collab.Feedback{Role: steps[i+1].Role, Text: text}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, err := range failures {
		if err != nil {
			return err
		}
	}
	_, err = one(len(steps)-1, draft, reviews)
	return err
}
