package taskrun

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// One connection, like the gateway. A nested query would hang the test
// instead of passing by accident.
func openStore(t *testing.T, file string) (*Store, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return s, db
}

func newStore(t *testing.T) (*Store, *sql.DB) {
	return openStore(t, filepath.Join(t.TempDir(), "gateway.sqlite"))
}

var reportSteps = []StepSpec{{ID: "ui"}, {ID: "tests", Needs: []string{"ui"}}, {ID: "review", Needs: []string{"ui", "tests"}}}

func draft(t *testing.T, s *Store, project string) string {
	t.Helper()
	id, err := s.Create(Draft{Project: project, TicketKey: "SST-42", TicketURL: "https://example.atlassian.net/browse/SST-42",
		Brief: "Add monthly sales report export", Proposed: []byte(`{"steps":[]}`)})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func approved(t *testing.T, s *Store, project string) string {
	t.Helper()
	id := draft(t, s, project)
	if err := s.Approve(id, Approval{Plan: []byte(`{"steps":["ui","tests","review"]}`), Hash: "hash-1", Branch: "feature/report", Head: "ref: refs/heads/feature/report", Steps: reportSteps}); err != nil {
		t.Fatal(err)
	}
	return id
}

func finish(t *testing.T, s *Store, id, step string, r Result) int {
	t.Helper()
	attempt, err := s.Begin(id, step, "hash-1")
	if err != nil {
		t.Fatalf("Begin(%s) = %v", step, err)
	}
	if err := s.Finish(id, step, attempt, r); err != nil {
		t.Fatalf("Finish(%s) = %v", step, err)
	}
	return attempt
}

func states(t *testing.T, s *Store, id string) string {
	t.Helper()
	run, steps, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	out := run.State
	if run.Reason != "" {
		out += "(" + run.Reason + ")"
	}
	for _, st := range steps {
		out += " " + st.ID + "=" + st.State
	}
	return out
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRunLifecycle(t *testing.T) {
	s, _ := newStore(t)
	id := approved(t, s, "project-a")
	if got := states(t, s, id); got != "approved ui=pending tests=pending review=pending" {
		t.Fatal(got)
	}
	done := Result{State: "done", Report: "Saved ui/report.js. Check passed.", Evidence: []byte(`{"check":{"exit":0},"files":["ui/report.js"]}`)}
	finish(t, s, id, "ui", done)
	if got := states(t, s, id); got != "running ui=done tests=pending review=pending" {
		t.Fatal(got)
	}
	finish(t, s, id, "tests", done)
	finish(t, s, id, "review", Result{State: "done", Report: "Approved."})
	run, steps, err := s.Get(id)
	if err != nil || run.State != "done" || run.TicketKey != "SST-42" || run.Branch != "feature/report" || run.PlanHash != "hash-1" ||
		string(run.Proposed) != `{"steps":[]}` || string(run.Plan) != `{"steps":["ui","tests","review"]}` || run.Brief == "" || !run.Updated.After(time.Time{}) {
		t.Fatalf("Get() = %+v, %v", run, err)
	}
	if len(steps) != 3 || steps[1].ID != "tests" || steps[1].Ordinal != 1 || len(steps[1].Needs) != 1 || steps[1].Attempts != 1 ||
		steps[0].Report != done.Report || string(steps[0].Evidence) != string(done.Evidence) || steps[0].Needs == nil {
		t.Fatalf("steps = %+v", steps)
	}
	attempts, err := s.Attempts(id)
	if err != nil || len(attempts) != 3 || attempts[0].State != "done" || attempts[0].Number != 1 || attempts[0].Ended.IsZero() {
		t.Fatalf("Attempts() = %+v, %v", attempts, err)
	}
	// A finished run frees the project and stays in its history.
	if _, ok, err := s.Current("project-a"); ok || err != nil {
		t.Fatalf("Current() after done = %v, %v", ok, err)
	}
	next := draft(t, s, "project-a")
	history, err := s.History("project-a", 10)
	if err != nil || len(history) != 2 || history[0].Brief != "" || (history[0].ID != next && history[1].ID != next) {
		t.Fatalf("History() = %+v, %v", history, err)
	}
	if _, _, err := s.Get("run_missing"); !errors.Is(err, ErrMissing) {
		t.Fatalf("Get(missing) = %v", err)
	}
}

func TestOneOpenRunPerProject(t *testing.T) {
	s, db := newStore(t)
	first := draft(t, s, "project-a")
	if _, err := s.Create(Draft{Project: "project-a", Brief: "Another ticket"}); !errors.Is(err, ErrActive) {
		t.Fatalf("second Create = %v", err)
	}
	if current, ok, err := s.Current("project-a"); !ok || current != first || err != nil {
		t.Fatalf("Current() = %q, %v, %v", current, ok, err)
	}
	draft(t, s, "project-b")
	// The index holds even when code skips the check.
	if _, err := db.Exec(`INSERT INTO task_runs(id, project, state, brief, created, updated) VALUES('run_x','project-a','paused','x',1,1)`); err == nil {
		t.Fatal("the database accepted a second open run")
	}
	if err := s.Close(first); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(first); !errors.Is(err, ErrState) {
		t.Fatalf("second Close = %v", err)
	}
	draft(t, s, "project-a")
}

func TestApprovalBindsThePlan(t *testing.T) {
	s, db := newStore(t)
	id := draft(t, s, "project-a")
	if _, err := s.Begin(id, "ui", "hash-1"); !errors.Is(err, ErrState) {
		t.Fatalf("Begin before approval = %v", err)
	}
	id2 := approved(t, s, "project-b")
	for _, hash := range []string{"", "hash-2", "HASH-1"} {
		if _, err := s.Begin(id2, "ui", hash); !errors.Is(err, ErrPlan) {
			t.Fatalf("Begin(%q) = %v", hash, err)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM task_attempts`); n != 0 {
		t.Fatalf("a refused start left %d attempts", n)
	}
	if err := s.Approve(id2, Approval{Plan: []byte(`{}`), Hash: "hash-2", Steps: reportSteps}); !errors.Is(err, ErrState) {
		t.Fatalf("second Approve = %v", err)
	}
	// Editing after approval goes back to a draft. The old approval dies.
	if err := s.Reopen(id2); err != nil {
		t.Fatal(err)
	}
	if got := states(t, s, id2); got != "draft" {
		t.Fatal(got)
	}
	if err := s.Approve(id2, Approval{Plan: []byte(`{"edited":true}`), Hash: "hash-2", Steps: reportSteps[:1]}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Begin(id2, "ui", "hash-1"); !errors.Is(err, ErrPlan) {
		t.Fatalf("Begin with the old approval = %v", err)
	}
	if _, err := s.Begin(id2, "ui", "hash-2"); err != nil {
		t.Fatal(err)
	}
	if err := s.Reopen(id2); !errors.Is(err, ErrState) {
		t.Fatalf("Reopen after start = %v", err)
	}
	if _, err := s.Begin(id2, "api", "hash-2"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Begin during a step = %v", err)
	}
}

func TestFailureBlocksDependents(t *testing.T) {
	s, _ := newStore(t)
	id := approved(t, s, "project-a")
	for _, step := range []string{"tests", "review"} {
		if _, err := s.Begin(id, step, "hash-1"); !errors.Is(err, ErrBlocked) {
			t.Fatalf("Begin(%s) before ui = %v", step, err)
		}
	}
	if _, err := s.Begin(id, "api", "hash-1"); !errors.Is(err, ErrMissing) {
		t.Fatalf("Begin(unknown) = %v", err)
	}
	finish(t, s, id, "ui", Result{State: "failed", Outcome: "check", Report: "Check failed (exit 1)."})
	if got := states(t, s, id); got != "paused(check) ui=failed tests=pending review=pending" {
		t.Fatal(got)
	}
	if _, err := s.Begin(id, "tests", "hash-1"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("Begin(tests) after a failed ui = %v", err)
	}
	// Only the failed step is retried.
	if attempt := finish(t, s, id, "ui", Result{State: "done", Report: "Fixed."}); attempt != 2 {
		t.Fatalf("retry attempt = %d", attempt)
	}
	finish(t, s, id, "tests", Result{State: "done"})
	if got := states(t, s, id); got != "running ui=done tests=done review=pending" {
		t.Fatal(got)
	}
}

func TestDoneIsFinal(t *testing.T) {
	s, db := newStore(t)
	id := approved(t, s, "project-a")
	attempt := finish(t, s, id, "ui", Result{State: "done", Report: "Saved."})
	if _, err := s.Begin(id, "ui", "hash-1"); !errors.Is(err, ErrDone) {
		t.Fatalf("Begin on a done step = %v", err)
	}
	for _, r := range []Result{{State: "failed", Outcome: "tool"}, {State: "done", Report: "Again."}} {
		if err := s.Finish(id, "ui", attempt, r); !errors.Is(err, ErrStale) {
			t.Fatalf("second Finish = %v", err)
		}
	}
	if err := s.Finish(id, "ui", attempt+1, Result{State: "done"}); !errors.Is(err, ErrStale) {
		t.Fatalf("Finish of an attempt that never started = %v", err)
	}
	// The trigger holds even when code skips the check.
	if _, err := db.Exec(`UPDATE task_steps SET state='pending' WHERE run=? AND step='ui'`, id); err == nil {
		t.Fatal("the database let a finished step change")
	}
	if n := count(t, db, `SELECT COUNT(*) FROM task_attempts WHERE run=? AND step='ui'`, id); n != 1 {
		t.Fatalf("ui has %d attempts", n)
	}
	if got := states(t, s, id); got != "running ui=done tests=pending review=pending" {
		t.Fatal(got)
	}
}

func TestOneAttemptAtATime(t *testing.T) {
	s, db := newStore(t)
	id := draft(t, s, "project-a")
	if err := s.Approve(id, Approval{Plan: []byte(`{}`), Hash: "hash-1", Steps: []StepSpec{{ID: "ui"}, {ID: "docs"}}}); err != nil {
		t.Fatal(err)
	}
	// Two Resume clicks at once start one attempt.
	var wg sync.WaitGroup
	results := make([]error, 8)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = s.Begin(id, "ui", "hash-1")
		}()
	}
	wg.Wait()
	started := 0
	for _, err := range results {
		if err == nil {
			started++
		} else if !errors.Is(err, ErrBusy) {
			t.Fatalf("concurrent Begin = %v", err)
		}
	}
	if n := count(t, db, `SELECT COUNT(*) FROM task_attempts`); started != 1 || n != 1 {
		t.Fatalf("%d starts, %d attempts", started, n)
	}
	// One step at a time, even for a step with no dependencies.
	if _, err := s.Begin(id, "docs", "hash-1"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Begin of a second step = %v", err)
	}
	if err := s.Pause(id, "stopped"); !errors.Is(err, ErrBusy) {
		t.Fatalf("Pause during a step = %v", err)
	}
	if err := s.Close(id); !errors.Is(err, ErrBusy) {
		t.Fatalf("Close during a step = %v", err)
	}
	if _, err := db.Exec(`INSERT INTO task_attempts(run, step, attempt, state, started) VALUES(?,'docs',1,'running',1)`, id); err == nil {
		t.Fatal("the database accepted a second running attempt")
	}
}

func TestRestartInterrupts(t *testing.T) {
	file := filepath.Join(t.TempDir(), "gateway.sqlite")
	s, db := openStore(t, file)
	id := approved(t, s, "project-a")
	done := Result{State: "done", Report: "Saved ui/report.js.", Evidence: []byte(`{"files":["ui/report.js"]}`)}
	finish(t, s, id, "ui", done)
	attempt, err := s.Begin(id, "tests", "hash-1")
	if err != nil {
		t.Fatal(err)
	}
	between := approved(t, s, "project-b")
	finish(t, s, between, "ui", done)
	waiting := approved(t, s, "project-c")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// The app starts again. Nothing reruns by itself.
	s, db = openStore(t, file)
	if got := states(t, s, id); got != "paused(interrupted) ui=done tests=interrupted review=pending" {
		t.Fatal(got)
	}
	if got := states(t, s, between); got != "paused(interrupted) ui=done tests=pending review=pending" {
		t.Fatal(got)
	}
	if got := states(t, s, waiting); got != "approved ui=pending tests=pending review=pending" {
		t.Fatal(got)
	}
	_, steps, _ := s.Get(id)
	if steps[0].Report != done.Report || string(steps[0].Evidence) != string(done.Evidence) || steps[0].Attempts != 1 {
		t.Fatalf("finished work changed: %+v", steps[0])
	}
	attempts, _ := s.Attempts(id)
	if len(attempts) != 2 || attempts[1].Step != "tests" || attempts[1].State != "interrupted" || attempts[1].Ended.IsZero() {
		t.Fatalf("Attempts() = %+v", attempts)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM task_attempts WHERE state='running'`); n != 0 {
		t.Fatalf("%d attempts still running", n)
	}
	// The old process can no longer report, and review stays blocked.
	if err := s.Finish(id, "tests", attempt, Result{State: "done"}); !errors.Is(err, ErrStale) {
		t.Fatalf("Finish from before the restart = %v", err)
	}
	if _, err := s.Begin(id, "review", "hash-1"); !errors.Is(err, ErrBlocked) {
		t.Fatalf("Begin(review) = %v", err)
	}
	if _, err := s.Begin(id, "ui", "hash-1"); !errors.Is(err, ErrDone) {
		t.Fatalf("Begin(ui) after restart = %v", err)
	}
	// A person resumes: one new attempt, for the interrupted step only.
	if again := finish(t, s, id, "tests", Result{State: "done"}); again != 2 {
		t.Fatalf("resumed attempt = %d", again)
	}
	finish(t, s, id, "review", Result{State: "done"})
	if got := states(t, s, id); got != "done ui=done tests=done review=done" {
		t.Fatal(got)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM task_attempts WHERE run=? AND step='ui'`, id); n != 1 {
		t.Fatalf("ui ran %d times", n)
	}
	// A second restart with nothing running changes nothing.
	if _, err := Open(db); err != nil {
		t.Fatal(err)
	}
	if got := states(t, s, id); got != "done ui=done tests=done review=done" {
		t.Fatal(got)
	}
}

func TestPauseAndClose(t *testing.T) {
	s, _ := newStore(t)
	id := approved(t, s, "project-a")
	if err := s.Pause(id, "stopped"); !errors.Is(err, ErrState) {
		t.Fatalf("Pause before start = %v", err)
	}
	finish(t, s, id, "ui", Result{State: "done"})
	finish(t, s, id, "tests", Result{State: "done"})
	// The reviewer's provider hits its limit. Finished edits stay.
	finish(t, s, id, "review", Result{State: "paused", Outcome: "limit"})
	if got := states(t, s, id); got != "paused(limit) ui=done tests=done review=paused" {
		t.Fatal(got)
	}
	attempt, err := s.Begin(id, "review", "hash-1")
	if err != nil || attempt != 2 {
		t.Fatalf("resume = %d, %v", attempt, err)
	}
	if err := s.Finish(id, "review", attempt, Result{State: "interrupted", Outcome: "stopped"}); err != nil {
		t.Fatal(err)
	}
	if got := states(t, s, id); got != "paused(stopped) ui=done tests=done review=interrupted" {
		t.Fatal(got)
	}
	if err := s.Close(id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Begin(id, "review", "hash-1"); !errors.Is(err, ErrState) {
		t.Fatalf("Begin on a closed run = %v", err)
	}
	if got := states(t, s, id); got != "closed ui=done tests=done review=interrupted" {
		t.Fatal(got)
	}

	// Stopping between steps pauses without touching any step.
	id = approved(t, s, "project-b")
	finish(t, s, id, "ui", Result{State: "done"})
	if err := s.Pause(id, "stopped"); err != nil {
		t.Fatal(err)
	}
	if got := states(t, s, id); got != "paused(stopped) ui=done tests=pending review=pending" {
		t.Fatal(got)
	}
	finish(t, s, id, "tests", Result{State: "done"})
	if got := states(t, s, id); got != "running ui=done tests=done review=pending" {
		t.Fatal(got)
	}
}

func TestInputLimits(t *testing.T) {
	s, _ := newStore(t)
	big := strings.Repeat("x", maxText+1)
	for name, d := range map[string]Draft{
		"no project":   {Brief: "x"},
		"no brief":     {Project: "p"},
		"long brief":   {Project: "p", Brief: big},
		"bad proposal": {Project: "p", Brief: "x", Proposed: []byte("{")},
		"bad text":     {Project: "p", Brief: "x\xff"},
	} {
		if _, err := s.Create(d); !errors.Is(err, ErrInput) {
			t.Errorf("Create(%s) = %v", name, err)
		}
	}
	id := draft(t, s, "project-a")
	plan := []byte(`{}`)
	for name, a := range map[string]Approval{
		"no plan":      {Hash: "h", Steps: reportSteps},
		"bad plan":     {Plan: []byte("nope"), Hash: "h", Steps: reportSteps},
		"no hash":      {Plan: plan, Steps: reportSteps},
		"no steps":     {Plan: plan, Hash: "h"},
		"empty id":     {Plan: plan, Hash: "h", Steps: []StepSpec{{}}},
		"duplicate id": {Plan: plan, Hash: "h", Steps: []StepSpec{{ID: "ui"}, {ID: "ui"}}},
		"unknown need": {Plan: plan, Hash: "h", Steps: []StepSpec{{ID: "ui", Needs: []string{"api"}}}},
		"self need":    {Plan: plan, Hash: "h", Steps: []StepSpec{{ID: "ui", Needs: []string{"ui"}}}},
		"too many":     {Plan: plan, Hash: "h", Steps: make([]StepSpec, maxSteps+1)},
	} {
		if err := s.Approve(id, a); !errors.Is(err, ErrInput) {
			t.Errorf("Approve(%s) = %v", name, err)
		}
	}
	if got := states(t, s, id); got != "draft" {
		t.Fatal(got)
	}
	if err := s.Approve(id, Approval{Plan: plan, Hash: "hash-1", Steps: reportSteps}); err != nil {
		t.Fatal(err)
	}
	attempt, err := s.Begin(id, "ui", "hash-1")
	if err != nil {
		t.Fatal(err)
	}
	for name, r := range map[string]Result{
		"unknown state":       {State: "skipped", Outcome: "x"},
		"done with a failure": {State: "done", Outcome: "check"},
		"failure, no class":   {State: "failed"},
		"class with spaces":   {State: "failed", Outcome: "usage limit"},
		"long report":         {State: "done", Report: big},
		"bad evidence":        {State: "done", Evidence: []byte("{")},
	} {
		if err := s.Finish(id, "ui", attempt, r); !errors.Is(err, ErrInput) {
			t.Errorf("Finish(%s) = %v", name, err)
		}
	}
	// A refused result leaves the attempt running.
	if got := states(t, s, id); got != "running ui=running tests=pending review=pending" {
		t.Fatal(got)
	}
	if err := s.Pause(id, "Not A Token"); !errors.Is(err, ErrInput) {
		t.Fatalf("Pause(bad reason) = %v", err)
	}
	if _, err := s.History("project-a", 0); !errors.Is(err, ErrInput) {
		t.Fatalf("History(0) = %v", err)
	}
}
