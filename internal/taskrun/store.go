// Package taskrun keeps ticket runs in the local database so they survive a
// restart of the app. It records what a person approved and what each step
// produced. It does not run tools, call Jira or read Git. Jira stays the
// source of tickets and the working tree stays the source of changes.
//
// Text arrives already screened. Callers apply the credential checks they
// use for handoffs before saving a brief or a report.
package taskrun

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	ErrMissing = errors.New("taskrun: no such run or step")
	ErrActive  = errors.New("taskrun: this project already has an open run")
	ErrState   = errors.New("taskrun: the run does not allow this now")
	ErrPlan    = errors.New("taskrun: the plan is not the one that was approved")
	ErrBusy    = errors.New("taskrun: a step is running")
	ErrBlocked = errors.New("taskrun: the step waits for steps that are not done")
	ErrDone    = errors.New("taskrun: the step is already done")
	ErrStale   = errors.New("taskrun: the attempt is no longer running")
	ErrInput   = errors.New("taskrun: a value is missing, malformed or too large")
)

const (
	maxSteps    = 32
	maxText     = 64 << 10
	maxEvidence = 1 << 20
)

// The two partial indexes are the last line of defence against duplicate
// work: one open run per project and one running attempt per run. The
// trigger makes a finished step permanent whatever later code does.
const schema = `
CREATE TABLE IF NOT EXISTS task_runs (
    id TEXT PRIMARY KEY, project TEXT NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
    ticket_key TEXT NOT NULL DEFAULT '', ticket_url TEXT NOT NULL DEFAULT '', brief TEXT NOT NULL,
    proposed TEXT NOT NULL DEFAULT '', plan TEXT NOT NULL DEFAULT '', plan_hash TEXT NOT NULL DEFAULT '',
    branch TEXT NOT NULL DEFAULT '', head TEXT NOT NULL DEFAULT '',
    created INTEGER NOT NULL, updated INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS task_runs_open ON task_runs(project)
    WHERE state IN ('draft','approved','running','paused');
CREATE INDEX IF NOT EXISTS task_runs_history ON task_runs(project, created DESC);
CREATE TABLE IF NOT EXISTS task_steps (
    run TEXT NOT NULL, step TEXT NOT NULL, ordinal INTEGER NOT NULL, needs TEXT NOT NULL,
    state TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, report TEXT NOT NULL DEFAULT '',
    failure TEXT NOT NULL DEFAULT '', evidence TEXT NOT NULL DEFAULT '', updated INTEGER NOT NULL,
    PRIMARY KEY (run, step)
);
CREATE TABLE IF NOT EXISTS task_attempts (
    run TEXT NOT NULL, step TEXT NOT NULL, attempt INTEGER NOT NULL, state TEXT NOT NULL,
    outcome TEXT NOT NULL DEFAULT '', started INTEGER NOT NULL, ended INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (run, step, attempt)
);
CREATE UNIQUE INDEX IF NOT EXISTS task_attempts_live ON task_attempts(run) WHERE state = 'running';
CREATE TRIGGER IF NOT EXISTS task_steps_final BEFORE UPDATE ON task_steps WHEN OLD.state = 'done'
BEGIN SELECT RAISE(ABORT, 'a finished step cannot change'); END;`

// Run states: draft, approved, running, paused, done, closed. The first
// four are open. A paused run waits for a person. Reason says why.
type Run struct {
	ID, Project, State, Reason  string
	TicketKey, TicketURL, Brief string
	Proposed, Plan              []byte
	PlanHash, Branch, Head      string
	Created, Updated            time.Time
}

// Step states: pending, running, done, failed, paused, interrupted.
type Step struct {
	ID              string
	Ordinal         int
	Needs           []string
	State           string
	Attempts        int
	Report, Failure string
	Evidence        []byte
	Updated         time.Time
}

type Attempt struct {
	Step           string
	Number         int
	State, Outcome string
	Started, Ended time.Time
}

type Draft struct {
	Project, TicketKey, TicketURL, Brief string
	Proposed                             []byte
}

// StepSpec is all the store needs from a plan step. The rest of the step
// stays inside the approved plan document.
type StepSpec struct {
	ID    string
	Needs []string
}

// Hash binds the approval to one exact plan. Branch and Head pin the
// checkout the person looked at.
type Approval struct {
	Plan         []byte
	Hash         string
	Branch, Head string
	Steps        []StepSpec
}

// State is done, failed, paused or interrupted. Outcome is a short class
// such as "check" or "limit" and is empty for done. Evidence is JSON.
type Result struct {
	State, Outcome, Report string
	Evidence               []byte
}

type Store struct {
	mu  sync.Mutex
	db  *sql.DB
	now func() time.Time
}

// Open creates the tables and marks work that was running when the app last
// stopped as interrupted. Nothing restarts by itself. Call it once per
// process, before any runner starts.
func Open(db *sql.DB) (*Store, error) {
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	s := &Store{db: db, now: time.Now}
	err := s.write(func(tx *sql.Tx, now int64) error {
		for _, q := range []string{
			`UPDATE task_steps SET state='interrupted', failure='interrupted', updated=? WHERE state='running'`,
			`UPDATE task_attempts SET state='interrupted', outcome='interrupted', ended=? WHERE state='running'`,
			`UPDATE task_runs SET state='paused', reason='interrupted', updated=? WHERE state='running'`,
		} {
			if _, err := tx.Exec(q, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) write(fn func(tx *sql.Tx, now int64) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx, s.now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

func text(v string, least, most int) bool {
	return utf8.ValidString(v) && len(v) >= least && len(v) <= most
}

func document(v []byte, most int) bool {
	return len(v) <= most && (len(v) == 0 || json.Valid(v))
}

func token(v string) bool {
	if v == "" || len(v) > 64 {
		return false
	}
	for _, c := range []byte(v) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' && c != '.' && c != ':' {
			return false
		}
	}
	return true
}

func open(state string) bool {
	return state == "draft" || state == "approved" || state == "running" || state == "paused"
}

func runState(tx *sql.Tx, id string) (state, hash string, err error) {
	err = tx.QueryRow(`SELECT state, plan_hash FROM task_runs WHERE id=?`, id).Scan(&state, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrMissing
	}
	return state, hash, err
}

func live(tx *sql.Tx, id string) (bool, error) {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM task_attempts WHERE run=? AND state='running'`, id).Scan(&n)
	return n > 0, err
}

// Create saves a new draft with the text a person approved for planning and
// the plan that was proposed. A project has one open run at a time.
func (s *Store) Create(d Draft) (string, error) {
	if !text(d.Project, 1, 128) || !text(d.TicketKey, 0, 64) || !text(d.TicketURL, 0, 2048) ||
		!text(d.Brief, 1, maxText) || !document(d.Proposed, maxText) {
		return "", ErrInput
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	id := "run_" + hex.EncodeToString(raw)
	err := s.write(func(tx *sql.Tx, now int64) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM task_runs WHERE project=? AND state IN ('draft','approved','running','paused')`, d.Project).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrActive
		}
		_, err := tx.Exec(`INSERT INTO task_runs(id, project, state, ticket_key, ticket_url, brief, proposed, created, updated) VALUES(?,?,'draft',?,?,?,?,?,?)`,
			id, d.Project, d.TicketKey, d.TicketURL, d.Brief, string(d.Proposed), now, now)
		return err
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// Approve fixes the plan and creates its steps. The store checks only that
// the steps can be stored. The plan rules belong to the caller.
func (s *Store) Approve(id string, a Approval) error {
	if len(a.Plan) == 0 || !document(a.Plan, maxText) || !text(a.Hash, 1, 128) || !text(a.Branch, 0, 512) ||
		!text(a.Head, 0, 512) || len(a.Steps) == 0 || len(a.Steps) > maxSteps {
		return ErrInput
	}
	known := map[string]bool{}
	for _, step := range a.Steps {
		if !text(step.ID, 1, 64) || known[step.ID] || len(step.Needs) > maxSteps {
			return ErrInput
		}
		known[step.ID] = true
	}
	needs := make([]string, len(a.Steps))
	for i, step := range a.Steps {
		list := []string{}
		for _, need := range step.Needs {
			if !known[need] || need == step.ID {
				return ErrInput
			}
			list = append(list, need)
		}
		raw, _ := json.Marshal(list)
		needs[i] = string(raw)
	}
	return s.write(func(tx *sql.Tx, now int64) error {
		state, _, err := runState(tx, id)
		if err != nil {
			return err
		}
		if state != "draft" {
			return ErrState
		}
		if _, err := tx.Exec(`UPDATE task_runs SET state='approved', plan=?, plan_hash=?, branch=?, head=?, updated=? WHERE id=?`,
			string(a.Plan), a.Hash, a.Branch, a.Head, now, id); err != nil {
			return err
		}
		for i, step := range a.Steps {
			if _, err := tx.Exec(`INSERT INTO task_steps(run, step, ordinal, needs, state, updated) VALUES(?,?,?,?,'pending',?)`,
				id, step.ID, i, needs[i], now); err != nil {
				return err
			}
		}
		return nil
	})
}

// Reopen returns an approved run that has not started to a draft, so an
// edited plan needs a new approval.
func (s *Store) Reopen(id string) error {
	return s.write(func(tx *sql.Tx, now int64) error {
		state, _, err := runState(tx, id)
		if err != nil {
			return err
		}
		if state != "approved" {
			return ErrState
		}
		if _, err := tx.Exec(`DELETE FROM task_steps WHERE run=?`, id); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE task_runs SET state='draft', plan='', plan_hash='', branch='', head='', updated=? WHERE id=?`, now, id)
		return err
	})
}

// Begin records that a step is about to start and returns the attempt
// number. The row is written before any tool runs, so a crash stays
// visible. It refuses a finished step, a step whose dependencies are not
// done, a second step at the same time and a plan other than the approved
// one.
func (s *Store) Begin(id, step, hash string) (int, error) {
	attempt := 0
	err := s.write(func(tx *sql.Tx, now int64) error {
		state, approved, err := runState(tx, id)
		if err != nil {
			return err
		}
		if state != "approved" && state != "running" && state != "paused" {
			return ErrState
		}
		if hash == "" || hash != approved {
			return ErrPlan
		}
		if busy, err := live(tx, id); err != nil {
			return err
		} else if busy {
			return ErrBusy
		}
		var current, needs string
		err = tx.QueryRow(`SELECT state, needs, attempts FROM task_steps WHERE run=? AND step=?`, id, step).Scan(&current, &needs, &attempt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMissing
		} else if err != nil {
			return err
		}
		switch current {
		case "done":
			return ErrDone
		case "running":
			return ErrBusy
		}
		var list []string
		if err := json.Unmarshal([]byte(needs), &list); err != nil {
			return err
		}
		for _, need := range list {
			var other string
			if err := tx.QueryRow(`SELECT state FROM task_steps WHERE run=? AND step=?`, id, need).Scan(&other); err != nil {
				return err
			}
			if other != "done" {
				return ErrBlocked
			}
		}
		attempt++
		if _, err := tx.Exec(`INSERT INTO task_attempts(run, step, attempt, state, started) VALUES(?,?,?,'running',?)`, id, step, attempt, now); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE task_steps SET state='running', failure='', attempts=?, updated=? WHERE run=? AND step=?`, attempt, now, id, step); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE task_runs SET state='running', reason='', updated=? WHERE id=?`, now, id)
		return err
	})
	if err != nil {
		return 0, err
	}
	return attempt, nil
}

// Finish closes the running attempt. A done step is final. Any other
// result pauses the run until a person decides, and steps that depend on
// this one stay blocked.
func (s *Store) Finish(id, step string, attempt int, r Result) error {
	done := r.State == "done"
	if (!done && r.State != "failed" && r.State != "paused" && r.State != "interrupted") || (done && r.Outcome != "") ||
		(!done && !token(r.Outcome)) || !text(r.Report, 0, maxText) || !document(r.Evidence, maxEvidence) {
		return ErrInput
	}
	return s.write(func(tx *sql.Tx, now int64) error {
		var current string
		err := tx.QueryRow(`SELECT state FROM task_attempts WHERE run=? AND step=? AND attempt=?`, id, step, attempt).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && current != "running") {
			return ErrStale
		} else if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE task_attempts SET state=?, outcome=?, ended=? WHERE run=? AND step=? AND attempt=?`, r.State, r.Outcome, now, id, step, attempt); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE task_steps SET state=?, report=?, failure=?, evidence=?, updated=? WHERE run=? AND step=?`,
			r.State, r.Report, r.Outcome, string(r.Evidence), now, id, step); err != nil {
			return err
		}
		state, reason := "paused", r.Outcome
		if done {
			var left int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM task_steps WHERE run=? AND state<>'done'`, id).Scan(&left); err != nil {
				return err
			}
			state, reason = "running", ""
			if left == 0 {
				state = "done"
			}
		}
		_, err = tx.Exec(`UPDATE task_runs SET state=?, reason=?, updated=? WHERE id=?`, state, reason, now, id)
		return err
	})
}

// Pause stops a running run between steps. While a step is running, finish
// its attempt as interrupted instead.
func (s *Store) Pause(id, reason string) error {
	if !token(reason) {
		return ErrInput
	}
	return s.settle(id, "paused", reason, func(state string) bool { return state == "running" })
}

// Close ends an open run for good. Its history stays.
func (s *Store) Close(id string) error {
	return s.settle(id, "closed", "", open)
}

func (s *Store) settle(id, to, reason string, allowed func(string) bool) error {
	return s.write(func(tx *sql.Tx, now int64) error {
		state, _, err := runState(tx, id)
		if err != nil {
			return err
		}
		if !allowed(state) {
			return ErrState
		}
		if busy, err := live(tx, id); err != nil {
			return err
		} else if busy {
			return ErrBusy
		}
		_, err = tx.Exec(`UPDATE task_runs SET state=?, reason=?, updated=? WHERE id=?`, to, reason, now, id)
		return err
	})
}

// Current returns the open run of a project, if it has one.
func (s *Store) Current(project string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var id string
	err := s.db.QueryRow(`SELECT id FROM task_runs WHERE project=? AND state IN ('draft','approved','running','paused')`, project).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return id, err == nil, err
}

// Get returns a run and its steps in plan order.
func (s *Store) Get(id string) (Run, []Step, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := Run{ID: id}
	var proposed, plan string
	var created, updated int64
	err := s.db.QueryRow(`SELECT project, state, reason, ticket_key, ticket_url, brief, proposed, plan, plan_hash, branch, head, created, updated FROM task_runs WHERE id=?`, id).
		Scan(&r.Project, &r.State, &r.Reason, &r.TicketKey, &r.TicketURL, &r.Brief, &proposed, &plan, &r.PlanHash, &r.Branch, &r.Head, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, nil, ErrMissing
	} else if err != nil {
		return Run{}, nil, err
	}
	r.Proposed, r.Plan = []byte(proposed), []byte(plan)
	r.Created, r.Updated = time.UnixMilli(created), time.UnixMilli(updated)
	rows, err := s.db.Query(`SELECT step, ordinal, needs, state, attempts, report, failure, evidence, updated FROM task_steps WHERE run=? ORDER BY ordinal`, id)
	if err != nil {
		return Run{}, nil, err
	}
	defer rows.Close()
	var steps []Step
	for rows.Next() {
		var st Step
		var needs, evidence string
		if err := rows.Scan(&st.ID, &st.Ordinal, &needs, &st.State, &st.Attempts, &st.Report, &st.Failure, &evidence, &updated); err != nil {
			return Run{}, nil, err
		}
		if err := json.Unmarshal([]byte(needs), &st.Needs); err != nil {
			return Run{}, nil, err
		}
		st.Evidence, st.Updated = []byte(evidence), time.UnixMilli(updated)
		steps = append(steps, st)
	}
	return r, steps, rows.Err()
}

// Attempts lists every attempt of a run, oldest first.
func (s *Store) Attempts(id string) ([]Attempt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT step, attempt, state, outcome, started, ended FROM task_attempts WHERE run=? ORDER BY started, step, attempt`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attempt
	for rows.Next() {
		var a Attempt
		var started, ended int64
		if err := rows.Scan(&a.Step, &a.Number, &a.State, &a.Outcome, &started, &ended); err != nil {
			return nil, err
		}
		a.Started = time.UnixMilli(started)
		if ended != 0 {
			a.Ended = time.UnixMilli(ended)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// History lists a project's runs, newest first, without the brief and the
// plan documents. Use Get for those.
func (s *Store) History(project string, limit int) ([]Run, error) {
	if limit < 1 || limit > 200 {
		return nil, ErrInput
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT id, state, reason, ticket_key, ticket_url, plan_hash, branch, head, created, updated FROM task_runs WHERE project=? ORDER BY created DESC, id LIMIT ?`, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		r := Run{Project: project}
		var created, updated int64
		if err := rows.Scan(&r.ID, &r.State, &r.Reason, &r.TicketKey, &r.TicketURL, &r.PlanHash, &r.Branch, &r.Head, &created, &updated); err != nil {
			return nil, err
		}
		r.Created, r.Updated = time.UnixMilli(created), time.UnixMilli(updated)
		out = append(out, r)
	}
	return out, rows.Err()
}
