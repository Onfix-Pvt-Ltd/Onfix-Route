package gateway

import (
	"reflect"
	"strings"
	"testing"

	"llmr.local/eval/whole"
)

func TestWholeTasksIsolated(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	before := f.state()
	const path = "/admin/lab/tasks"
	for _, key := range []string{"", f.store.key} {
		f.send(path, key, object{}, 401)
		f.send(path+"/report", key, object{}, 401)
	}
	f.send(path, f.admin, object{"live": true}, 400)
	f.send(path, f.admin, object{"base_url": "http://127.0.0.1"}, 400)
	f.lab.replay.Lock()
	f.send(path, f.admin, object{}, 429)
	f.lab.replay.Unlock()
	raw := f.send(path, f.admin, object{}, 200)
	for _, forbidden := range []string{f.store.key, f.admin, "127.0.0.1", "replace_return", "shipping/free.go", "total >= threshold", "total_minor", "authorization", "edit_1"} {
		if strings.Contains(raw, forbidden) {
			t.Fatal("private fixture or routing details in the report")
		}
	}
	r := comparisonDecode[whole.Report](t, raw)
	for _, side := range []whole.Score{r.Candidate, r.Baseline} {
		if side.Tasks != 24 || side.Successful != 22 || side.OnTime != 24 || side.Calls != 48 || side.Edits != 12 || side.TotalUSD == nil || side.PerSuccessUSD == nil {
			t.Fatalf("unexpected results %+v", side)
		}
	}
	if len(r.Checks) != 3 || !r.Simulated || len(r.Rows) != 24 {
		t.Fatal("expected paired tasks and three recovery checks")
	}
	for _, p := range r.Rows {
		want := "passed"
		if p.Task == "code-04" || p.Task == "invoice-07" {
			want = "incorrect"
		}
		if p.Candidate.Status != want || p.Baseline.Status != want {
			t.Fatalf("bad result for %s", p.Task)
		}
	}
	calls := 0
	for _, c := range r.Checks {
		if !c.Passed {
			t.Fatalf("recovery %+v", c)
		}
		calls += len(c.Result.Turns)
	}
	if calls != 8 {
		t.Fatal("unexpected control count")
	}
	t.Logf("LLMR %d/%d direct %d/%d, %d scored turns per side, %d recovery turns. Simulated cost %.6f per path, %.9f per success.", r.Candidate.Successful, r.Candidate.Tasks, r.Baseline.Successful, r.Baseline.Tasks, r.Candidate.Calls, calls, *r.Candidate.TotalUSD, *r.Candidate.PerSuccessUSD)
	copy := r
	copy.Finding = "private-test-content"
	copy.Candidate.Successful = 999
	copy.Checks[0].Expected = "private-test-content"
	reviewed := f.send(path+"/report", f.admin, copy, 200)
	if reviewed != raw {
		t.Fatal("re-import did not recalculate a canonical report")
	}
	copy.Rows[1].Task = copy.Rows[0].Task
	f.send(path+"/report", f.admin, copy, 400)
	f.send(path+"/report", f.admin, object{"live": true}, 400)
	if !reflect.DeepEqual(before, f.state()) {
		t.Fatal("test changed real gateway state")
	}
}
