package gateway

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"
)

const practiceIdle = 15 * time.Minute

type lesson struct {
	key, name, title, detail, hint string
	options                        []PracticeOption
	answer, evidence               string
}

// Only these symbolic answers can reach the exercise. A choice describes
// an intention, never a URL, path, model ID, credential or message.
var practiceLessons = []lesson{
	{
		key: "connect", name: "Connect", title: "Connect a sample app",
		detail:   "Review the changes to a temporary .env file. LLMR will save the original settings, apply the changes and test a streamed reply.",
		hint:     "The app will use the local gateway URL and the auto alias. Its temporary key stays hidden. Choose Connect & test to continue.",
		evidence: "Cedar returned a complete stream through the app’s new local connection.",
	},
	{
		key: "explain", name: "Explain the route", title: "Which model answered the app?",
		detail: "The app requested auto. Use the route and the reply to identify where that request went.",
		hint:   "Follow the route to its last stop. The gateway forwards requests to the pinned model.",
		options: []PracticeOption{
			{"gateway", "LLMR", "The gateway generated the reply itself."},
			{"cedar", "Cedar", "The gateway forwarded auto to the pinned local model."},
			{"cloud", "A hosted model", "The auto alias picked a cloud provider."},
		}, answer: "cedar", evidence: "The auto alias followed the local pin to Cedar.",
	},
	{
		key: "add", name: "Add a model", title: "Prepare a private backup",
		detail: "Keep the app on this device. Choose a backup to register and verify. Then we’ll simulate an outage on Cedar.",
		hint:   "A loopback address stays on this computer. Select Willow to check it without changing the active route.",
		options: []PracticeOption{
			{"private", "Willow", "Private endpoint on 127.0.0.1 · Chat Completions"},
			{"hosted", "Hosted endpoint", "Remote provider · Requires cloud access"},
		}, answer: "private", evidence: "Willow passed a local stream check. Cedar then returned a simulated HTTP 503.",
	},
	{
		key: "recover", name: "Recover", title: "Cedar is unavailable",
		detail: "The sample request stopped after one attempt. Choose how to get a new reply while keeping Local only enabled.",
		hint:   "Willow is verified and available. Select it to change the sample pin and send a new test.",
		options: []PracticeOption{
			{"retry", "Keep using Cedar", "The outage is still active."},
			{"willow", "Switch to Willow", "Use the verified local backup and test the app."},
			{"cloud", "Send to a hosted provider", "This would take the request off this device."},
		}, answer: "willow", evidence: "Willow returned a complete reply. The sample app still used auto.",
	},
	{
		key: "undo", name: "Undo", title: "Restore the original setup",
		detail:   "End the simulated outage, undo the model switch and test Cedar. Then disconnect the sample app and compare its settings with the original file.",
		hint:     "Restore & verify checks both the model pin and the exact contents of the sample .env file.",
		evidence: "Cedar answered again. The original pin, policy and sample file matched exactly.",
	},
}

type practiceRun struct {
	id              string
	revision, index int
	started, last   time.Time
	report          PracticeReport
	message         string
	sandbox         *practiceSandbox
}

type practiceManager struct {
	mu     sync.Mutex
	closed bool
	timer  *time.Timer
	run    *practiceRun
}

func initialPractice(status string) PracticeReport {
	report := PracticeReport{Schema: "llmr.practice.v1", Status: status}
	for _, l := range practiceLessons {
		report.Steps = append(report.Steps, PracticeStep{Key: l.key, Name: l.name})
	}
	return report
}

func (r *practiceRun) updateTime(now time.Time) {
	if r.report.Status != "running" {
		return
	}
	r.report.ElapsedMS = max(r.report.ElapsedMS, now.Sub(r.started).Milliseconds())
	elapsed := r.report.ElapsedMS
	for i := 0; i < r.index; i++ {
		elapsed -= r.report.Steps[i].ElapsedMS
	}
	if r.index < len(r.report.Steps) {
		r.report.Steps[r.index].ElapsedMS = elapsed
	}
}

func (m *practiceManager) finish(status string, now time.Time) {
	r := m.run
	r.updateTime(now)
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	if err := r.sandbox.close(); err != nil {
		status = "failed"
		r.message = "The temporary workspace could not be fully removed. Check temporary storage permissions."
	}
	r.sandbox = nil
	r.revision++
	r.report.Status = status
}

func (m *practiceManager) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	if m.timer != nil {
		m.timer.Stop()
	}
	if m.run != nil && m.run.sandbox != nil {
		m.run.sandbox.close()
	}
	m.run = nil
}

// Reads never extend the idle window. An old timer may already have fired
// while a step was in progress. Check both the run and its last activity.
func (m *practiceManager) expire(now time.Time) {
	r := m.run
	if r != nil && r.sandbox != nil && now.Sub(r.last) >= practiceIdle {
		r.message = ""
		m.finish("expired", r.last.Add(practiceIdle))
	}
}
func (m *practiceManager) touch(now time.Time) {
	r := m.run
	r.last = now
	if m.timer != nil {
		m.timer.Stop()
	}
	m.timer = time.AfterFunc(practiceIdle, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.run == r {
			m.expire(time.Now())
		}
	})
}

func (m *practiceManager) view(now time.Time) PracticeState {
	s := PracticeState{Destination: "Cedar", Status: "idle", Options: []PracticeOption{}, Title: "Practice your first connection", Detail: "Connect a sample app, recover from an outage and undo the changes. Only the disposable practice workspace is affected."}
	r := m.run
	if r == nil {
		s.Report = initialPractice("idle")
		return s
	}
	r.updateTime(now)
	s.ID, s.Revision, s.Status, s.Message = r.id, r.revision, r.report.Status, r.message
	s.Report = r.report
	s.Report.Steps = slices.Clone(r.report.Steps)
	switch s.Status {
	case "running":
		l := practiceLessons[r.index]
		s.Step, s.Title, s.Detail = l.key, l.title, l.detail
		if l.options != nil {
			s.Options = l.options
		}
		if r.report.Steps[r.index].HintUsed {
			s.Hint = l.hint
		}
		if r.index == 0 {
			s.Preview = r.sandbox.preview
		}
		s.Connected = r.index > 0
		s.BackupReady = r.index >= 3
		s.Outage = r.index == 3
		if r.index >= 4 {
			s.Destination = "Willow"
		}
	case "complete":
		s.Title = "Original setup restored"
		s.Detail = "The sample app is disconnected and the temporary workspace has been removed. Your own routes stayed unchanged."
	case "stopped":
		s.Title = "Practice stopped"
		s.Detail = "The temporary workspace has been removed. You can start a fresh exercise at any time."
	case "expired":
		s.Title = "Practice expired"
		s.Detail = "After 15 minutes without an action, the temporary workspace was removed. Start again for a fresh exercise."
	case "failed":
		s.Title = "Practice could not finish"
		s.Detail = "Check that loopback connections and temporary storage are available, then start a new exercise."
	}
	return s
}

func (r *practiceRun) choose(choice string) bool {
	l := practiceLessons[r.index]
	return choice == "" && l.answer == "" || slices.ContainsFunc(l.options, func(o PracticeOption) bool { return o.Value == choice })
}

func (m *practiceManager) advance(ctx context.Context, in PracticeInput) {
	r := m.run
	r.revision++
	s := &r.report.Steps[r.index]
	l := practiceLessons[r.index]
	r.message = ""
	if in.Action == "hint" {
		if !s.HintUsed {
			r.report.Hints++
			s.HintUsed = true
		}
	} else if in.Choice != l.answer {
		r.report.WrongChoices++
		s.WrongChoices++
		switch l.key {
		case "explain":
			r.message = "Check the end of the route. The app asked for auto and a pinned model produced the reply."
		case "add":
			r.message = "Local only blocks remote endpoints. Choose a private model on this device."
		case "recover":
			if in.Choice == "retry" {
				r.message = "Cedar is still unavailable. Choose a healthy local model."
			} else {
				r.message = "The local policy blocks that destination. No request was sent."
			}
		}
	} else {
		if err := r.sandbox.perform(ctx, l.key); err != nil {
			r.message = "The check did not verify the expected result. This step was left incomplete."
			m.finish("failed", time.Now())
			return
		}
		r.updateTime(time.Now())
		s.Complete, s.Evidence = true, l.evidence
		r.index++
		if r.index == len(practiceLessons) {
			r.report.Restored = true
			m.finish("complete", time.Now())
			return
		}
	}
	m.touch(time.Now())
}

func (m *practiceManager) handle(w http.ResponseWriter, req *http.Request) {
	var in PracticeInput
	write := req.Method == http.MethodPost
	if write && !bind(w, req, &in) {
		return
	}
	// Hold the exercise lock only. Real inference and configuration never
	// wait on practice. Every action checks the revision visible to its user.
	m.mu.Lock()
	if m.closed || req.Context().Err() != nil {
		m.mu.Unlock()
		problem(w, 503, "closing", "The gateway is stopping.")
		return
	}
	m.expire(time.Now())
	status := http.StatusOK
	if write {
		ctx, cancel := context.WithTimeout(req.Context(), 6*time.Second)
		status = m.apply(ctx, in)
		cancel()
	}
	var state PracticeState
	if status == http.StatusOK {
		state = m.view(time.Now())
	}
	m.mu.Unlock()
	switch status {
	case http.StatusOK:
		respond(w, state)
	case http.StatusConflict:
		problem(w, status, "practice_changed", "The exercise changed or expired. Refresh the practice view to continue.")
	case http.StatusBadRequest:
		problem(w, status, "invalid_choice", "Choose one of the actions shown for this step.")
	default:
		problem(w, status, "practice_unavailable", "Cannot open a practice workspace. Check loopback and temporary storage permissions.")
	}
}

func (m *practiceManager) apply(ctx context.Context, in PracticeInput) int {
	r := m.run
	if in.Action == "start" {
		if in.Choice != "" {
			return 400
		}
		// A stale "Try again" must never discard another tab's receipt.
		if r == nil && (in.ID != "" || in.Revision != 0) ||
			r != nil && (r.sandbox != nil || in.ID != r.id || in.Revision != r.revision) {
			return 409
		}
		box, err := newPracticeSandbox(ctx)
		if err != nil {
			return 503
		}
		now := time.Now()
		m.run = &practiceRun{id: token("exercise_"), started: now, revision: 1, report: initialPractice("running"), sandbox: box}
		m.touch(now)
		return 200
	}
	if r == nil || in.ID != r.id || in.Revision != r.revision {
		return 409
	}
	if in.Action == "clear" && r.sandbox == nil && in.Choice == "" {
		m.run = nil
		return 200
	}
	if r.sandbox == nil {
		return 409
	}
	switch in.Action {
	case "stop":
		if in.Choice != "" {
			return 400
		}
		r.message = ""
		m.finish("stopped", time.Now())
	case "hint":
		if in.Choice != "" {
			return 400
		}
		m.advance(ctx, in)
	default:
		if in.Action != practiceLessons[r.index].key || !r.choose(in.Choice) {
			return 400
		}
		m.advance(ctx, in)
	}
	return 200
}
