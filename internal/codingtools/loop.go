package codingtools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"llmr.local/internal/terminal"
)

const MaxRounds = 4

// LoopPlan is produced by local review. Only the user can supply the check.
// Report text can never become a command, route or stopping policy.
type LoopPlan struct {
	Task, Lead, Check string
	Rounds            int
}

func (p LoopPlan) Reviewer() string {
	if p.Lead == "claude" {
		return "codex"
	}
	return "claude"
}

type LoopEvent struct {
	Round   int    `json:"round"`
	Phase   string `json:"phase"`
	Tool    string `json:"tool"`
	State   string `json:"state"`
	Message string `json:"message"`
	Output  string `json:"output,omitempty"`
}
type LoopResult struct {
	Round   int    `json:"round"`
	State   string `json:"state"`
	Message string `json:"message"`
}
type loopRunner struct {
	account func(context.Context) error
	turn    func(context.Context, string, assignment, func() bool) (Report, error)
	check   func(context.Context, string) (terminal.Result, string)
	valid   func() bool
	emit    func(LoopEvent)
}

func CheckLoop(ctx context.Context, dir string) (PairStatus, error) {
	p, err := newPair(dir)
	if err != nil {
		return PairStatus{}, err
	}
	return p.inspect(ctx, false), nil
}

func RunLoop(ctx context.Context, dir string, plan LoopPlan, valid func() bool, emit func(LoopEvent)) LoopResult {
	p, err := newPair(dir)
	if err != nil {
		return LoopResult{1, "failed", err.Error()}
	}
	r := loopRunner{valid: valid, emit: emit, turn: p.runTurn,
		check: func(ctx context.Context, command string) (terminal.Result, string) {
			// This stream has already been filtered and bounded by terminal.Run.
			// Keep the diagnostic local to the initiating dashboard.
			var output strings.Builder
			result := terminal.Run(ctx, p.project, command, func(chunk string) { output.WriteString(chunk) })
			text := strings.TrimSpace(output.String())
			if len(text) > 4096 {
				text = "…" + strings.ToValidUTF8(text[len(text)-4090:], "")
			}
			if result.Truncated {
				text += "…"
			}
			if sensitiveReport.MatchString(text) {
				text = "Output hidden because it may contain credentials."
			}
			return result, text
		},
		account: func(ctx context.Context) error {
			s := p.inspect(ctx, false)
			if !s.Ready {
				return errors.New(s.Reason)
			}
			if !s.CanLaunch {
				return errors.New("Automatic collaboration requires Windows.")
			}
			return nil
		}}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	return r.run(ctx, plan)
}

func (r loopRunner) run(ctx context.Context, p LoopPlan) LoopResult {
	if p.Rounds < 1 || p.Rounds > MaxRounds || (p.Lead != "codex" && p.Lead != "claude") || strings.TrimSpace(p.Task) == "" || (p.Check != "" && terminal.Validate(p.Check) != nil) {
		return LoopResult{1, "failed", "Review the task and round limit again."}
	}
	round := 1
	end := func(state, msg string) LoopResult { return LoopResult{round, state, msg} }
	fail := func(err error) LoopResult {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return end("timeout", "The 30-minute limit was reached. Check saved changes before continuing.")
		}
		if ctx.Err() != nil || !r.valid() {
			return end("failed", errAccount.Error())
		}
		return end("failed", err.Error())
	}
	active := func() bool { return ctx.Err() == nil && r.valid() }
	send := func(phase, tool, state, text string) {
		r.emit(LoopEvent{Round: round, Phase: phase, Tool: tool, State: state, Message: text})
	}
	turn := func(tool string, job assignment) (Report, error) {
		if !active() {
			return Report{}, errAccount
		}
		send("account", tool, "running", "Confirming both subscription logins…")
		if err := r.account(ctx); err != nil {
			send("account", tool, "failed", err.Error())
			return Report{}, err
		}
		if !active() {
			return Report{}, errAccount
		}
		send("account", tool, "done", "Subscription logins verified.")
		role := job.Role
		label := "Working on the saved project…"
		if role == "review" {
			label = "Checking the saved work against your task…"
		} else if round > 1 {
			label = "Addressing the review findings…"
		}
		send(role, tool, "running", label)
		if !active() {
			return Report{}, errAccount
		}
		report, err := r.turn(ctx, tool, job, active)
		if err != nil {
			send(role, tool, "failed", err.Error())
			return Report{}, err
		}
		if !active() {
			return Report{}, errAccount
		}
		state := "done"
		if report.Status == "blocked" || report.Status == "changes" {
			state = report.Status
		}
		send(role, tool, state, report.Summary)
		return report, nil
	}
	check := "No local check configured."
	if p.Check != "" {
		check = "A local check is scheduled after this edit."
	}
	var feedback, previous string
	for ; ; round++ {
		work, err := turn(p.Lead, assignment{Task: p.Task, Round: round, Role: "implement", Partner: p.Reviewer(), Handoff: feedback, Check: check})
		if err != nil {
			return fail(err)
		}
		if work.Status == "blocked" {
			return end("blocked", work.Summary)
		}
		if work.Status != "ready" {
			return fail(errReport)
		}
		passed := false
		if p.Check != "" {
			if !active() {
				return fail(errAccount)
			}
			send("check", "local", "running", "Running the approved project check…")
			if !active() {
				return fail(errAccount)
			}
			res, output := r.check(ctx, p.Check)
			if !active() {
				return fail(errAccount)
			}
			switch {
			case res.State == "completed" && res.ExitCode == 0:
				passed = true
				check = "Local check passed (exit 0)."
				send("check", "local", "done", check)
			case res.State == "failed" && res.ExitCode > 0:
				check = fmt.Sprintf("Local check failed (exit %d). Inspect the relevant code and tests.", res.ExitCode)
				r.emit(LoopEvent{Round: round, Phase: "check", Tool: "local", State: "failed", Message: check, Output: output})
			default:
				msg := "The project check could not run. Review the command before continuing."
				if res.State == "timeout" {
					msg = "The project check exceeded two minutes. Review it before continuing."
				}
				r.emit(LoopEvent{Round: round, Phase: "check", Tool: "local", State: "failed", Message: msg, Output: output})
				return end("blocked", msg)
			}
		}
		review, err := turn(p.Reviewer(), assignment{Task: p.Task, Round: round, Role: "review", Partner: p.Lead, Handoff: work.Summary, Check: check})
		if err != nil {
			return fail(err)
		}
		if !active() {
			return fail(errAccount)
		}
		switch review.Status {
		case "blocked":
			return end("blocked", review.Summary)
		case "approved":
			if p.Check == "" {
				return end("reviewed", "The reviewer approved the work. No local check was configured.")
			}
			if passed {
				return end("complete", "The project check passed and the reviewer approved the work.")
			}
			feedback = check + " Approval cannot override a failing check."
		case "changes":
			feedback = review.Summary
		default:
			return fail(errReport)
		}
		if round == p.Rounds {
			return end("limit", "Round limit reached with outstanding work. "+feedback)
		}
		fingerprint := work.Summary + "\n" + feedback + "\n" + check
		if previous == fingerprint {
			return end("stalled", "The same handoff repeated. Refine the task or resolve the blocker. "+feedback)
		}
		previous = fingerprint
	}
}
