package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
)

const practicePath = "/admin/practice"

func practiceCall(t *testing.T, f *fixture, in any) PracticeState {
	t.Helper()
	raw := f.send(practicePath, f.admin, in, 200)
	for _, forbidden := range []string{f.admin, f.store.key, "fixture_", "llmr-practice-", "gateway.sqlite", "llmr_" + "key"} {
		if strings.Contains(raw, forbidden) {
			t.Fatal("exposed a private identifier")
		}
	}
	return comparisonDecode[PracticeState](t, raw)
}
func stepInput(s PracticeState, action, choice string) PracticeInput {
	return PracticeInput{ID: s.ID, Revision: s.Revision, Action: action, Choice: choice}
}

func TestPracticeJourney(t *testing.T) {
	f := setup(t, t.TempDir())
	u := newComparisonUpstream(t)
	verifiedComparisonModel(f, comparisonInput(u, comparisonReference, true))
	before := f.state()
	start := PracticeInput{Action: "start"}
	for _, key := range []string{"", f.store.key} {
		f.send(practicePath, key, nil, 401)
		f.send(practicePath, key, start, 401)
	}
	for _, bad := range []object{{"action": "start", "base_url": "https://unapproved.invalid/"}, {"action": "start", "file": ".env"}, {"action": "start", "choice": "Willow"}} {
		f.send(practicePath, f.admin, bad, 400)
	}
	if s := practiceCall(t, f, nil); s.Status != "idle" || s.ID != "" {
		t.Fatal("unexpected initial state")
	}
	s := practiceCall(t, f, start)
	if s.Step != "connect" || s.Connected || s.ID == "" || !strings.Contains(s.Preview, "OPENAI_API_KEY=[redacted]") {
		t.Fatal("bad preview", s.Status)
	}
	f.send(practicePath, f.admin, start, 409)
	box := f.practice.run.sandbox
	if strings.Contains(s.Preview, box.gateway.store.key) {
		t.Fatal("sample credential exposed")
	}
	original, err := os.ReadFile(box.file)
	if err != nil || string(original) != sampleEnv {
		t.Fatal("preview changed sample app")
	}
	stale := stepInput(s, "connect", "")
	s = practiceCall(t, f, stale)
	if !s.Connected || s.Destination != "Cedar" || s.Step != "explain" || s.Preview != "" {
		t.Fatal("connect", s)
	}
	f.send(practicePath, f.admin, stale, 409)
	f.send(practicePath, f.admin, stepInput(s, "explain", "https://unapproved.invalid/"), 400)
	f.send(practicePath, f.admin, stepInput(s, "undo", ""), 400)
	s = practiceCall(t, f, stepInput(s, "explain", "gateway"))
	if s.Step != "explain" || s.Message == "" || s.Report.WrongChoices != 1 {
		t.Fatal("wrong answer advanced")
	}
	for range 2 {
		s = practiceCall(t, f, stepInput(s, "hint", ""))
	}
	if s.Hint == "" || s.Report.Hints != 1 || box.cedar.calls.Load() != 2 {
		t.Fatal("unexpected hint side effect")
	}
	s = practiceCall(t, f, stepInput(s, "explain", "cedar"))
	if s.Hint != "" || s.Message != "" || s.Step != "add" {
		t.Fatal(s.Step)
	}
	s = practiceCall(t, f, stepInput(s, "add", "hosted"))
	if s.Step != "add" || box.willow.calls.Load() != 0 {
		t.Fatal("unapproved backup")
	}
	s = practiceCall(t, f, stepInput(s, "add", "private"))
	if s.Step != "recover" || !s.Outage || !s.BackupReady || box.willow.calls.Load() != 1 || box.cedar.calls.Load() != 3 {
		t.Fatal("did not reproduce outage", s)
	}
	for _, choice := range []string{"cloud", "retry"} {
		s = practiceCall(t, f, stepInput(s, "recover", choice))
	}
	if s.Step != "recover" || box.willow.calls.Load() != 1 || box.cedar.calls.Load() != 3 {
		t.Fatal("dispatched despite a blocked answer")
	}
	s = practiceCall(t, f, stepInput(s, "recover", "willow"))
	if s.Step != "undo" || s.Outage || s.Destination != "Willow" || !s.Connected {
		t.Fatal("recovery", s)
	}
	s = practiceCall(t, f, stepInput(s, "undo", ""))
	if s.Status != "complete" || s.Connected || s.Report.Hints != 1 || s.Report.WrongChoices != 4 || !s.Report.Restored {
		t.Fatal("summary", s)
	}
	if box.willow.calls.Load() != 2 || box.cedar.calls.Load() != 4 {
		t.Fatal("unexpected model calls")
	}
	for _, step := range s.Report.Steps {
		if !step.Complete || step.Evidence == "" || step.ElapsedMS < 0 {
			t.Fatal("missing evidence")
		}
	}
	if _, err := os.Stat(box.dir); !os.IsNotExist(err) {
		t.Fatal("sample directory persisted")
	}
	raw, _ := json.Marshal(s.Report)
	if strings.Contains(string(raw), s.ID) || strings.Contains(string(raw), "127.0.0.1") || strings.Contains(string(raw), box.gateway.store.key) {
		t.Fatal("export contained temporary state")
	}
	if !reflect.DeepEqual(s, practiceCall(t, f, nil)) {
		t.Fatal("receipt changed after completion")
	}
	if v := practiceCall(t, f, stepInput(s, "clear", "")); v.Status != "idle" || v.ID != "" {
		t.Fatal("clear failed")
	}
	if !reflect.DeepEqual(before, f.state()) {
		t.Fatal("real gateway state changed")
	}
}

func TestPracticeConcurrentActionsExpiryAndStop(t *testing.T) {
	f := setup(t, t.TempDir())
	start := PracticeInput{Action: "start"}
	s := practiceCall(t, f, start)
	run := f.practice.run
	dir := run.sandbox.dir
	raw, _ := json.Marshal(stepInput(s, "connect", ""))
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for range cap(codes) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, practicePath, strings.NewReader(string(raw)))
			f.practice.handle(w, req)
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	success := 0
	for c := range codes {
		if c == 200 {
			success++
		} else if c != 409 {
			t.Fatal("unexpected HTTP status", c)
		}
	}
	if success != 1 || run.sandbox.cedar.calls.Load() != 2 {
		t.Fatal("duplicate dispatch")
	}
	f.practice.mu.Lock()
	f.practice.expire(run.last.Add(practiceIdle))
	f.practice.mu.Unlock()
	expired := practiceCall(t, f, nil)
	if expired.Status != "expired" || expired.Report.Restored || expired.Report.ElapsedMS < practiceIdle.Milliseconds() {
		t.Fatal("expiry", expired)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("idle run left files behind")
	}
	f.send(practicePath, f.admin, start, 409)
	s = practiceCall(t, f, stepInput(expired, "start", ""))
	if s.ID == expired.ID {
		t.Fatal("run identity reused")
	}
	f.send(practicePath, f.admin, stepInput(expired, "clear", ""), 409)
	dir = f.practice.run.sandbox.dir
	s = practiceCall(t, f, stepInput(s, "stop", ""))
	if s.Status != "stopped" || s.Report.Restored {
		t.Fatal("early stop counted as restoration")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("stop left files behind")
	}
	f.send(practicePath, f.admin, stepInput(expired, "start", ""), 409)
	practiceCall(t, f, stepInput(s, "start", ""))
	dir = f.practice.run.sandbox.dir
	f.close()
	f.close = nil
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("shutdown left files behind")
	}
}

func TestPracticeConflictingEditFailsClosed(t *testing.T) {
	f := setup(t, t.TempDir())
	s := practiceCall(t, f, PracticeInput{Action: "start"})
	for _, choice := range []string{"", "cedar", "private", "willow"} {
		s = practiceCall(t, f, stepInput(s, s.Step, choice))
	}
	box := f.practice.run.sandbox
	if err := os.WriteFile(box.file, []byte("OPENAI_BASE_URL=https://unapproved.invalid/v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s = practiceCall(t, f, stepInput(s, "undo", ""))
	if s.Status != "failed" || s.Report.Restored || s.Report.Steps[4].Complete || box.cedar.calls.Load() != 3 {
		t.Fatal("restore ignored conflicting file")
	}
	if _, err := os.Stat(box.dir); !os.IsNotExist(err) {
		t.Fatal("failed run left files behind")
	}
}
