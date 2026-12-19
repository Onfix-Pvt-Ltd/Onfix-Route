package gateway

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"llmr.local/eval/pilot"
	"llmr.local/pkg/lab"
)

type labSourceList struct {
	Sources []lab.Source `json:"sources"`
}

func labSources(t *testing.T, f *fixture) map[string]lab.Source {
	t.Helper()
	raw := f.send("/admin/lab", f.admin, nil, 200)
	assertLabRedacted(t, raw)
	result := comparisonDecode[labSourceList](t, raw)
	sources := make(map[string]lab.Source)
	for _, source := range result.Sources {
		if source.ID == "" || sources[source.ID].ID != "" {
			t.Fatalf("invalid or duplicate lab source: %+v", source)
		}
		sources[source.ID] = source
	}
	return sources
}

func TestLabSampleAuthValidationAndRepeatability(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	req := object{"id": "sample"}
	for _, key := range []string{"", f.store.key} {
		f.send("/admin/lab", key, nil, 401)
		f.send("/admin/lab/replay", key, req, 401)
	}
	sources := labSources(t, f)
	sample := sources["sample"]
	if len(sources) != 1 || sample.ID != "sample" || sample.Suite != "sample" ||
		!sample.Illustrative || sample.Blocked != "" || sample.Tasks != 300 || len(sample.Models) < 2 {
		t.Fatalf("invalid sample source: %+v", sample)
	}

	before := f.state()
	first := comparisonDecode[lab.Report](t, f.send("/admin/lab/replay", f.admin, req, 200))
	second := comparisonDecode[lab.Report](t, f.send("/admin/lab/replay", f.admin, req, 200))
	if !reflect.DeepEqual(first, second) {
		t.Fatal("identical sample replay was not deterministic")
	}
	if first.Tasks != sample.Tasks || first.Groups < 2 || !first.Source.Illustrative || len(first.Policies) != 6 {
		t.Fatalf("sample did not return the full simulated replay: tasks=%d groups=%d policies=%d", first.Tasks, first.Groups, len(first.Policies))
	}
	for _, policy := range first.Policies {
		if policy.Tasks != first.Tasks || len(policy.Rows) != first.Tasks {
			t.Fatalf("sample policy lacks a matched outcome for every task: %s", policy.Key)
		}
	}
	narrowed := comparisonDecode[lab.Report](t, f.send("/admin/lab/replay", f.admin, object{"id": "sample", "family": "invoice", "first_ms": 500, "total_ms": 1000, "router_ms": 25, "volume": 1000}, 200))
	if narrowed.Tasks < 1 || narrowed.Tasks >= first.Tasks || narrowed.Scenario.Family != "invoice" || narrowed.Scenario.FirstMS != 500 || narrowed.Scenario.Volume != 1000 {
		t.Fatal("sample workload and scenario controls were not applied")
	}
	omitted := []string{}
	for _, model := range sample.Models[1:] {
		omitted = append(omitted, model.ID)
	}
	for name, invalid := range map[string]object{
		"missing ID":            {},
		"unknown family":        {"id": "sample", "family": "private"},
		"negative overhead":     {"id": "sample", "router_usd": -1},
		"negative volume":       {"id": "sample", "volume": -1},
		"bad deadlines":         {"id": "sample", "first_ms": 1000, "total_ms": 999},
		"long deadline":         {"id": "sample", "total_ms": 120001},
		"omit reference":        {"id": "sample", "omit": []string{sample.Models[0].ID}},
		"omit all rivals":       {"id": "sample", "omit": omitted},
		"unknown omitted model": {"id": "sample", "omit": []string{"unknown-model"}},
		"extra field":           {"id": "sample", "unexpected": true},
	} {
		t.Run(name, func(t *testing.T) {
			f.send("/admin/lab/replay", f.admin, invalid, 400)
		})
	}
	f.send("/admin/lab/replay", f.admin, object{"id": "missing-run"}, 404)
	for _, path := range []string{"/admin/lab/template", "/admin/lab/match"} {
		for _, key := range []string{"", f.store.key} {
			f.send(path, key, req, 401)
		}
	}
	sheetRaw := f.send("/admin/lab/template", f.admin, req, 200)
	assertLabRedacted(t, sheetRaw)
	for _, blocked := range []string{"correct", "accepted", "group", "shape", "prompt", "cost_usd", "first_ms", "outcome", "origin", "label"} {
		if strings.Contains(sheetRaw, "\""+blocked+"\"") {
			t.Fatalf("worksheet leaked %s", blocked)
		}
	}
	file := comparisonDecode[lab.MatchFile](t, sheetRaw)
	if len(file.Decisions) != 300 || file.Decisions[0].DecisionMS != nil || file.Decisions[0].Model != "" {
		t.Fatal("worksheet prefilled a result")
	}
	overhead, extra := 0.0, 0
	for i := range file.Decisions {
		v := &file.Decisions[i]
		v.Status, v.Model = "routed", file.Models[1]
		v.DecisionMS, v.DecisionUSD, v.ExtraCalls = &overhead, &overhead, &extra
	}
	file.Router, file.Version = "Test router", "1.0"
	body, _ := json.Marshal(file)
	in := object{"scenario": req, "candidate": "rules", "baseline": "import", "file_json": string(body)}
	if len(body) <= 32<<10 {
		t.Fatal("expected a worksheet larger than the ordinary admin request limit")
	}
	matchRaw := f.send("/admin/lab/match", f.admin, in, 200)
	assertLabRedacted(t, matchRaw)
	if strings.Contains(matchRaw, "file_json") || strings.Contains(matchRaw, "\"decisions\"") {
		t.Fatal("unexpected worksheet in export")
	}
	matched := comparisonDecode[lab.MatchReport](t, matchRaw)
	if matched.Overall.Tasks != 300 || matched.Overall.Baseline.ModelCalls != 300 || matched.Overall.Groups != 150 || matched.MatrixID != file.MatrixID {
		t.Fatal("lost matched evidence")
	}
	in["file_json"] = strings.Replace(string(body), `"task":`, `"task":"private-test-content","task":`, 1)
	if strings.Contains(f.send("/admin/lab/match", f.admin, in, 400), "private-test-content") {
		t.Fatal("error exposed private fields")
	}
	f.send("/admin/lab/match", f.admin, object{"scenario": object{"id": "missing-run"}}, 404)
	f.send("/admin/lab/match", f.admin, object{"scenario": req, "url": "https://unapproved.invalid/"}, 400)
	f.lab.replay.Lock()
	f.send("/admin/lab/match", f.admin, object{"scenario": req}, 429)
	f.lab.replay.Unlock()
	f.send("/admin/tests/profile", f.admin, object{"id": "sample", "mode": "shadow"}, 409)
	after := f.state()
	if u.dispatch.Load() != 0 || u.probes.Load() != 1 || before.Pinned != after.Pinned || after.Experiment != nil || len(before.Receipts) != len(after.Receipts) {
		t.Fatal("offline sample replay dispatched inference, recorded activity or changed the active profile")
	}
}

func labInvoiceCase(group string, number int) pilot.Case {
	return pilot.Case{
		Group:    group,
		Document: fmt.Sprintf("Supplier: Autumn Orchard\nInvoice LAB-DOC-%03d\nIssued 2026-03-10\nTotal due USD %d.15", number, number),
		Answer:   json.RawMessage(fmt.Sprintf(`{"invoice_number":"LAB-DOC-%03d","invoice_date":"2026-03-10","currency":"USD","total_minor":%d}`, number, number*100+15)),
	}
}

func assertLabRedacted(t *testing.T, raw string) {
	t.Helper()
	for _, private := range []string{"LAB-DOC-", "Autumn Orchard", "private-study-group-", "private-holdout-group-", "Private layout", `"messages"`, `"answer"`, comparisonCredential(comparisonReference), comparisonCredential(comparisonCandidate)} {
		if strings.Contains(strings.ToLower(raw), strings.ToLower(private)) {
			t.Fatalf("private evidence reached durable/public data: %q", private)
		}
	}
}

func TestLabStudyReplayAndHoldoutSeparation(t *testing.T) {
	dir := t.TempDir()
	f := setup(t, dir)
	u := newComparisonUpstream(t)
	ref := verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	alt := verifiedComparisonModel(f, comparisonInput(u, comparisonCandidate, true))
	f.send("/admin/pin", f.admin, object{"id": ref}, 200)

	study := comparisonRequest(ref, alt)
	study.Suite = "study"
	study.Cases = []pilot.Case{
		labInvoiceCase("private-study-group-A", 1),
		labInvoiceCase("private-study-group-A", 2),
		labInvoiceCase("private-study-group-B", 3),
		labInvoiceCase(" PRIVATE-STUDY-GROUP-B ", 4),
		labInvoiceCase("private-study-group-C", 5),
		labInvoiceCase("private-study-group-C", 6),
	}
	// A valid extraction fixture with a layout outside the independent checker.
	study.Cases[5].Document = "Private layout. Supplier's bill LAB-DOC-006 issued 10 March 2026 is payable at USD 6.15."
	var err error
	u.tasks, err = pilot.Tasks("study", study.Cases)
	if err != nil {
		t.Fatal(err)
	}
	q := comparisonQuote(f, study)
	if q.Groups != 3 || q.Calls != len(study.Cases)*2 || len(q.Tasks) != len(study.Cases) || u.dispatch.Load() != 0 {
		t.Fatal("private study preview did not match the submitted cases")
	}
	badStudy := study
	badStudy.Independent = true
	f.send("/admin/tests/preview", f.admin, badStudy, 400)

	holdout := comparisonRequest(ref, alt)
	holdout.Suite, holdout.Independent = "holdout", true
	// Previews must not consume cases. A stale holdout preview may exist
	// before the study is committed, but must fail admission afterwards.
	holdout.Cases = []pilot.Case{labInvoiceCase("private-study-group-A", 80)}
	stale := comparisonQuote(f, holdout)
	run := comparisonStart(f, q)
	report, raw := comparisonWait(f, run.ID)
	f.lab.workers.Wait()
	assertLabRedacted(t, raw)
	if report.Status != "complete" || report.Eligible || report.Done != 12 || len(report.Rows) != 12 || u.dispatch.Load() != 12 {
		t.Fatalf("study did not produce a complete development-only matrix: %+v", report.Run)
	}
	for _, score := range report.Scores {
		if score.Eligible {
			t.Fatal("private development data qualified a production score")
		}
	}
	taskGroup := map[string]int{}
	for _, row := range report.Rows {
		if row.Group < 1 || row.Shape == nil {
			t.Fatalf("missing grouping or prompt-shape metadata: task=%s", row.Task)
		}
		if previous, ok := taskGroup[row.Task]; ok && previous != row.Group {
			t.Fatal("different group indices across the same task's deployments")
		}
		taskGroup[row.Task] = row.Group
		unsupported := row.Task == u.tasks[5].ID
		if unsupported {
			if row.Checked != nil || !row.Correct {
				t.Fatal("unsupported invoice must remain unverified even when the independent grade passes")
			}
			continue
		}
		correct := row.Task != u.tasks[0].ID || row.ID != alt
		if row.Checked == nil || *row.Checked != correct || row.Correct != correct {
			t.Fatalf("checker or independent grade did not match the visible document: task=%s deployment=%s", row.Task, row.ID)
		}
	}
	groups := map[int]bool{}
	for i := 0; i < len(u.tasks); i += 2 {
		group := taskGroup[u.tasks[i].ID]
		if groups[group] || group != taskGroup[u.tasks[i+1].ID] {
			t.Fatal("study grouped related variants incorrectly")
		}
		groups[group] = true
	}

	studySource := labSources(t, f)[run.ID]
	if studySource.Suite != "study" || studySource.Blocked != "" || studySource.Illustrative || studySource.Tasks != 6 {
		t.Fatalf("invalid private development source: %+v", studySource)
	}
	req := object{"id": run.ID}
	replayRaw := f.send("/admin/lab/replay", f.admin, req, 200)
	assertLabRedacted(t, replayRaw)
	worksheet := f.send("/admin/lab/template", f.admin, req, 200)
	assertLabRedacted(t, worksheet)
	head := f.send("/admin/lab/match", f.admin, object{"scenario": req, "budget_usd": 0}, 200)
	assertLabRedacted(t, head)
	card := f.send("/admin/lab/scorecard", f.admin, object{"scenario": req, "budget_usd": 0}, 200)
	assertLabRedacted(t, card)
	score := comparisonDecode[ScorecardReport](t, card)
	if score.Source.Illustrative || score.Assigned != 6 || score.Comparisons[0].Overall.Groups != 3 || score.Comparisons[0].Budget.Candidate.Attempted != 0 {
		t.Fatal("private scorecard lost source, group or spending cap")
	}
	v := comparisonDecode[lab.MatchReport](t, head)
	if v.Source.Illustrative || v.Overall.Tasks != 6 || v.Overall.Groups != 3 || v.Overall.AccuracyLow != nil || v.Budget == nil || v.Budget.Candidate.Attempted != 0 {
		t.Fatal("private paired analysis lost group or price data")
	}
	replayed := comparisonDecode[lab.Report](t, replayRaw)
	if replayed.Tasks != 6 || replayed.Groups != 3 || replayed.Folds < 2 || replayed.Folds > 3 {
		t.Fatalf("replay did not preserve independent groups: tasks=%d groups=%d folds=%d", replayed.Tasks, replayed.Groups, replayed.Folds)
	}
	for _, policy := range replayed.Policies {
		groupFold := map[int]int{}
		for _, row := range policy.Rows {
			group := taskGroup[row.Task]
			if fold, ok := groupFold[group]; ok && fold != row.Fold {
				t.Fatal("related variants were split across replay folds")
			}
			groupFold[group] = row.Fold
		}
	}
	if !reflect.DeepEqual(replayed, comparisonDecode[lab.Report](t, f.send("/admin/lab/replay", f.admin, req, 200))) {
		t.Fatal("saved private study replay did not reproduce its results")
	}
	f.send("/admin/tests/profile", f.admin, object{"id": run.ID, "mode": "shadow"}, 409)
	f.send("/admin/tests/profile", f.admin, object{"id": run.ID, "mode": "pilot"}, 409)
	f.send("/admin/tests/run", f.admin, object{"token": stale.Token}, 409)

	// Both group and document consumption apply across suites, including
	// normalized group/whitespace variations with otherwise fresh inputs.
	holdout.Cases = []pilot.Case{labInvoiceCase(" PRIVATE-STUDY-GROUP-A ", 81)}
	f.send("/admin/tests/preview", f.admin, holdout, 400)
	holdout.Cases = []pilot.Case{study.Cases[0]}
	holdout.Cases[0].Group = "private-holdout-group-new"
	holdout.Cases[0].Document = strings.ReplaceAll(holdout.Cases[0].Document, "\n", "\r\n")
	f.send("/admin/tests/preview", f.admin, holdout, 400)
	if u.dispatch.Load() != 12 || u.probes.Load() != 2 {
		t.Fatal("study replay, approval attempts or rejected previews made upstream requests")
	}

	holdout.Cases = []pilot.Case{labInvoiceCase("private-holdout-group-X", 90), labInvoiceCase("private-holdout-group-Y", 91)}
	u.tasks, err = pilot.Tasks("holdout", holdout.Cases)
	if err != nil {
		t.Fatal(err)
	}
	holdoutRun := comparisonStart(f, comparisonQuote(f, holdout))
	hReport, hRaw := comparisonWait(f, holdoutRun.ID)
	f.lab.workers.Wait()
	assertLabRedacted(t, hRaw)
	if hReport.Status != "complete" || hReport.Done != 4 {
		t.Fatal("fresh independent holdout was not completed")
	}
	for _, row := range hReport.Rows {
		if row.Group != 0 || row.Checked != nil || row.Shape != nil {
			t.Fatal("qualification holdout leaked replay-specific metadata")
		}
	}
	holdoutSource := labSources(t, f)[holdoutRun.ID]
	if holdoutSource.Suite != "holdout" || holdoutSource.Blocked == "" {
		t.Fatal("saved holdout was accidentally offered as development evidence")
	}
	f.send("/admin/lab/replay", f.admin, object{"id": holdoutRun.ID}, 409)
	f.send("/admin/lab/template", f.admin, object{"id": holdoutRun.ID}, 409)
	f.send("/admin/lab/match", f.admin, object{"scenario": object{"id": holdoutRun.ID}}, 409)
	f.send("/admin/lab/scorecard", f.admin, object{"scenario": object{"id": holdoutRun.ID}, "preset": "quick"}, 409)
	study.Cases = []pilot.Case{labInvoiceCase("PRIVATE-HOLDOUT-GROUP-X", 92)}
	f.send("/admin/tests/preview", f.admin, study, 400)
	study.Cases = []pilot.Case{holdout.Cases[0]}
	study.Cases[0].Group = "private-study-group-fresh"
	f.send("/admin/tests/preview", f.admin, study, 400)
	if u.dispatch.Load() != 16 || u.probes.Load() != 2 || f.state().Pinned != ref || f.state().Experiment != nil {
		t.Fatal("replay and holdout boundaries changed serving state or sent extra calls")
	}

	f.close()
	f.close = nil
	// Inspect the durable store itself to catch accidental persistence that
	// an API redaction step could mask.
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err == nil {
			assertLabRedacted(t, string(data))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f = setup(t, dir)
	afterRestart := comparisonDecode[lab.Report](t, f.send("/admin/lab/replay", f.admin, req, 200))
	if f.send("/admin/lab/template", f.admin, req, 200) != worksheet || f.send("/admin/lab/match", f.admin, object{"scenario": req, "budget_usd": 0}, 200) != head {
		t.Fatal("offline benchmark changed after restart")
	}
	if !reflect.DeepEqual(replayed, afterRestart) || u.dispatch.Load() != 16 || u.probes.Load() != 2 {
		t.Fatal("study replay requires no upstream session, credential or redispatch after restart")
	}
	f.send("/admin/lab/replay", f.admin, object{"id": holdoutRun.ID}, 409)
}
