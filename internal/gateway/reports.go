package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"llmr.local/pkg/route"
)

var testStorage = errors.New("Could not update the comparison journal. Check free space and permissions.")

func newLab(s *store) (*laboratory, error) {
	_, err := s.db.Exec(`
 PRAGMA foreign_keys=ON;
 CREATE TABLE IF NOT EXISTS comparisons(seq INTEGER PRIMARY KEY, id TEXT UNIQUE NOT NULL, summary BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS grades(run TEXT REFERENCES comparisons(id) ON DELETE CASCADE, ordinal INTEGER, item BLOB NOT NULL, PRIMARY KEY(run,ordinal));
 CREATE TABLE IF NOT EXISTS consumed_cases(seal TEXT PRIMARY KEY);
 CREATE TABLE IF NOT EXISTS frozen_runs(run TEXT PRIMARY KEY);
 CREATE TABLE IF NOT EXISTS pilot_pending(id TEXT PRIMARY KEY, run TEXT NOT NULL);
 BEGIN;
 INSERT OR IGNORE INTO frozen_runs(run) SELECT run FROM pilot_pending;
 DELETE FROM pilot_pending;
 COMMIT;
 CREATE TABLE IF NOT EXISTS approved_models(run TEXT PRIMARY KEY REFERENCES comparisons(id) ON DELETE CASCADE, baseline TEXT NOT NULL, alternative TEXT NOT NULL);
 `)
	if err != nil {
		return nil, err
	}
	l := &laboratory{store: s, quotes: map[string]*batch{}}
	runs, err := l.recent()
	if err != nil {
		return nil, err
	}
	for _, v := range runs {
		if v.Status != "running" {
			continue
		}
		// No resumption. Leave the last durable reservation in place.
		v.Status = "interrupted"
		v.Detail = "The gateway stopped. Usage may be incomplete. No requests were replayed."
		v.Cost = nil
		now := time.Now().UTC()
		v.Finished = &now
		if err = l.saveRun(v, nil); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (l *laboratory) fresh(seals []string) error {
	b, _ := json.Marshal(seals)
	var used bool
	if err := l.store.db.QueryRow("SELECT EXISTS(SELECT 1 FROM consumed_cases WHERE seal IN (SELECT value FROM json_each(?)))", string(b)).Scan(&used); err != nil {
		return testStorage
	}
	if used {
		return errors.New("This group or document was used before. Choose fresh examples for each private comparison.")
	}
	return nil
}
func (l *laboratory) recent() ([]Run, error) {
	rows, err := l.store.db.Query("SELECT summary FROM comparisons ORDER BY seq DESC LIMIT 12")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Run{}
	for rows.Next() {
		var b []byte
		var r Run
		if rows.Scan(&b) != nil || json.Unmarshal(b, &r) != nil {
			return nil, testStorage
		}
		result = append(result, r)
	}
	return result, rows.Err()
}
func (l *laboratory) report(id string) (Report, error) {
	return l.loadReport(id, false)
}
func (l *laboratory) loadReport(id string, developmentOnly bool) (Report, error) {
	var out Report
	var b []byte
	if err := l.store.db.QueryRow("SELECT summary FROM comparisons WHERE id=?", id).Scan(&b); err != nil {
		return out, err
	}
	if json.Unmarshal(b, &out.Run) != nil {
		return out, testStorage
	}
	if developmentOnly && labSource(out.Run).Blocked != "" {
		// In particular, never fetch qualification grades into a replay.
		return out, nil
	}
	rows, err := l.store.db.Query("SELECT item FROM grades WHERE run=? AND ordinal<=? ORDER BY ordinal", id, out.Done)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Rows = []route.Observation{}
	for rows.Next() {
		var v route.Observation
		if rows.Scan(&b) != nil || json.Unmarshal(b, &v) != nil {
			return out, testStorage
		}
		out.Rows = append(out.Rows, v)
	}
	return out, rows.Err()
}
func (g *Gateway) listRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := g.lab.recent()
	if err != nil {
		problem(w, 500, "storage", testStorage.Error())
		return
	}
	g.store.mu.RLock()
	cfg := g.store.snapshot()
	g.store.mu.RUnlock()
	respond(w, object{"runs": runs, "profile": cfg.Experiment, "quotas": g.quotas.list(cfg)})
}
func (g *Gateway) fetchReport(w http.ResponseWriter, r *http.Request) {
	report, err := g.lab.report(r.URL.Query().Get("id"))
	if err != nil {
		problem(w, 404, "missing_report", "Select a comparison from recent results.")
		return
	}
	respond(w, report)
}

func (l *laboratory) reserve(run Run, b *batch, protect string) error {
	tx, err := l.store.db.Begin()
	if err != nil {
		return testStorage
	}
	defer tx.Rollback()
	if len(b.seals) > 0 {
		values, _ := json.Marshal(b.seals)
		if _, err = tx.Exec("INSERT INTO consumed_cases(seal) SELECT value FROM json_each(?)", string(values)); err != nil {
			return errors.New("Could not reserve fresh private cases. Check for reused documents or groups.")
		}
	}
	raw, err := json.Marshal(run)
	if err != nil {
		return testStorage
	}
	if _, err = tx.Exec("INSERT INTO comparisons(id,summary) VALUES(?,?)", run.ID, raw); err != nil {
		return testStorage
	}
	if run.Suite == "holdout" {
		if _, err = tx.Exec("INSERT INTO approved_models(run,baseline,alternative) VALUES(?,?,?)", run.ID, b.keys[0], b.keys[1]); err != nil {
			return testStorage
		}
	}
	if _, err = tx.Exec("DELETE FROM comparisons WHERE id<>? AND seq NOT IN (SELECT seq FROM comparisons ORDER BY seq DESC LIMIT 12)", protect); err != nil {
		return testStorage
	}
	if tx.Commit() != nil {
		return testStorage
	}
	return nil
}

func (l *laboratory) saveRun(r Run, obs *route.Observation) error {
	b, err := json.Marshal(r)
	if err != nil {
		return testStorage
	}
	tx, err := l.store.db.Begin()
	if err != nil {
		return testStorage
	}
	defer tx.Rollback()
	if obs != nil {
		raw, e := json.Marshal(obs)
		if e != nil {
			return testStorage
		}
		if _, err = tx.Exec("INSERT INTO grades(run,ordinal,item) VALUES(?,?,?)", r.ID, r.Done, raw); err != nil {
			return testStorage
		}
	}
	if _, err = tx.Exec("UPDATE comparisons SET summary=? WHERE id=?", b, r.ID); err != nil {
		return testStorage
	}
	return tx.Commit()
}

func (g *Gateway) startTests(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Token string `json:"token"`
	}
	if !bind(w, r, &v) {
		return
	}
	l := g.lab
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.quotes[v.Token]
	if l.closed || b == nil || !b.WithinCap || !time.Now().Before(b.Expires) {
		problem(w, 409, "preview_required", "This preview expired, was used or exceeded its cap. Review the comparison again.")
		return
	}
	if l.active != "" {
		problem(w, 409, "already_running", "A comparison is already running. Wait or cancel it first.")
		return
	}
	if b.Suite != "demo" {
		for i, m := range b.Models {
			if _, err := g.currentTarget(b, i); err != nil {
				problem(w, 409, "stale_preview", err.Error())
				return
			}
			if err := g.quotas.check(m.ID, m.Revision, b.units[i], len(b.Tasks), false); err != nil {
				problem(w, 429, "quota_exhausted", err.Error())
				return
			}
		}
	}
	vrun := Run{ID: token("test_")[:21], TestPlan: b.TestPlan, Status: "running", Created: time.Now().UTC(), Held: b.Ceiling, Scores: []route.Evidence{}}
	g.store.mu.RLock()
	var protect string
	if p := g.store.cfg.Experiment; p != nil {
		protect = p.RunID
	}
	g.store.mu.RUnlock()
	if err := l.reserve(vrun, b, protect); err != nil {
		problem(w, 409, "comparison_reservation", err.Error())
		return
	}
	b.timer.Stop()
	delete(l.quotes, v.Token)
	ctx, cancel := context.WithCancel(context.Background())
	l.active = vrun.ID
	l.cancel = cancel
	l.workers.Add(1)
	go func() {
		defer l.workers.Done()
		defer func() {
			cancel()
			l.mu.Lock()
			defer l.mu.Unlock()
			l.active = ""
			l.cancel = nil
		}()
		g.executeComparison(ctx, b, vrun)
	}()
	respond(w, vrun)
}
func (g *Gateway) cancelTests(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if !bind(w, r, &in) {
		return
	}
	l := g.lab
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == "" || in.ID != l.active {
		problem(w, 409, "not_running", "This comparison is no longer running.")
		return
	}
	l.cancel()
	respond(w, object{"ok": true})
}
