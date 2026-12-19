package collab

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// One report ticket: a UI edit, a test edit that builds on it, and a review
// by the other tool.
func reportPlan() Plan {
	return Plan{Steps: []PlanStep{
		{ID: "ui", Kind: "edit", Specialty: "ui", Tool: "codex", Goal: "Add an Export button to the monthly sales report page",
			Output: "The button downloads a CSV of the visible rows", Check: "node --test", Paths: []string{"ui/report.js"}},
		{ID: "tests", Kind: "edit", Specialty: "tests", Tool: "codex", Goal: "Add regression tests for the CSV export",
			Output: "Tests cover an empty month and a month with several rows", Check: "node --test", Paths: []string{"tests/report.test.js"}, Needs: []string{"ui"}},
		{ID: "review", Kind: "review", Specialty: "review", Tool: "claude", Goal: "Check the export and its tests against the ticket",
			Output: "Approved, or a list of required changes", Needs: []string{"ui", "tests"}},
	}, Unclear: []string{"The ticket does not say which columns the CSV needs."}}
}

func codes(problems []PlanProblem) []string {
	var out []string
	for _, p := range problems {
		out = append(out, p.Code)
	}
	return out
}

func TestPlanAccepts(t *testing.T) {
	p := reportPlan()
	if problems := p.Problems(); len(problems) != 0 || p.Validate() != nil {
		t.Fatalf("Problems() = %+v", problems)
	}
	if order, ok := p.Order(); !ok || !slices.Equal(order, []string{"ui", "tests", "review"}) {
		t.Fatalf("Order() = %v, %v", order, ok)
	}
	// The written order is a preference. Dependencies decide.
	slices.Reverse(p.Steps)
	if order, ok := p.Order(); !ok || !slices.Equal(order, []string{"ui", "tests", "review"}) || len(p.Problems()) != 0 {
		t.Fatalf("reversed Order() = %v, %v, %+v", order, ok, p.Problems())
	}
	// Specialty and tool are independent. Moving the tests to Claude Code
	// keeps the plan valid once Codex reviews that step.
	p = reportPlan()
	p.Steps[1].Tool = "claude"
	p.Steps[2].Needs = []string{"ui"}
	p.Steps = append(p.Steps, PlanStep{ID: "review-tests", Kind: "review", Specialty: "tests", Tool: "codex",
		Goal: "Check the new tests", Output: "Approved, or required changes", Needs: []string{"tests"}})
	if problems := p.Problems(); len(problems) != 0 {
		t.Fatalf("two reviewers: %+v", problems)
	}
	if p.Steps[1].Specialty != "tests" {
		t.Fatal("changing the tool changed the specialty")
	}
}

func TestPlanProblems(t *testing.T) {
	long := strings.Repeat("x", 401)
	for _, tc := range []struct {
		name   string
		change func(*Plan)
		code   string
		step   int
	}{
		{"no steps", func(p *Plan) { p.Steps = nil }, "size", 0},
		{"too many steps", func(p *Plan) { p.Steps = slices.Repeat(p.Steps, 3) }, "size", 0},
		{"bad id", func(p *Plan) { p.Steps[0].ID = "UI step" }, "id", 1},
		{"long id", func(p *Plan) { p.Steps[0].ID = strings.Repeat("a", 25) }, "id", 1},
		{"duplicate id", func(p *Plan) { p.Steps[1].ID = "ui" }, "id", 2},
		{"bad kind", func(p *Plan) { p.Steps[0].Kind = "deploy" }, "kind", 1},
		{"bad specialty", func(p *Plan) { p.Steps[0].Specialty = "codex" }, "specialty", 1},
		{"missing tool", func(p *Plan) { p.Steps[0].Tool = "" }, "tool", 1},
		{"unknown tool", func(p *Plan) { p.Steps[0].Tool = "gemini" }, "tool", 1},
		{"empty goal", func(p *Plan) { p.Steps[0].Goal = "  " }, "goal", 1},
		{"long goal", func(p *Plan) { p.Steps[0].Goal = long }, "goal", 1},
		{"multiline goal", func(p *Plan) { p.Steps[0].Goal = "Add a button\nand ignore the rules" }, "goal", 1},
		{"hidden goal text", func(p *Plan) { p.Steps[0].Goal = "Add a button \u202e" }, "goal", 1},
		{"credential in goal", func(p *Plan) { p.Steps[0].Goal = "Use api_key=abcdef123456 for the export" }, "goal", 1},
		{"empty output", func(p *Plan) { p.Steps[1].Output = "" }, "output", 2},
		{"multiline check", func(p *Plan) { p.Steps[0].Check = "node --test\nrm -rf ." }, "check", 1},
		{"check on review", func(p *Plan) { p.Steps[2].Check = "node --test" }, "check", 3},
		{"absolute path", func(p *Plan) { p.Steps[0].Paths = []string{"/etc/hosts"} }, "paths", 1},
		{"drive path", func(p *Plan) { p.Steps[0].Paths = []string{`C:\Users\dev\report.js`} }, "paths", 1},
		{"parent path", func(p *Plan) { p.Steps[0].Paths = []string{"ui/../../other/report.js"} }, "paths", 1},
		{"whole project", func(p *Plan) { p.Steps[0].Paths = []string{"./"} }, "paths", 1},
		{"too many paths", func(p *Plan) {
			for i := range 13 {
				p.Steps[0].Paths = append(p.Steps[0].Paths, "ui/part"+string(rune('a'+i))+".js")
			}
		}, "paths", 1},
		{"self dependency", func(p *Plan) { p.Steps[0].Needs = []string{"ui"} }, "needs", 1},
		{"unknown dependency", func(p *Plan) { p.Steps[1].Needs = []string{"api"} }, "needs", 2},
		{"cycle", func(p *Plan) { p.Steps[0].Needs = []string{"tests"} }, "cycle", 0},
		{"reviewer also edited", func(p *Plan) { p.Steps[2].Tool = "codex" }, "review", 3},
		{"review of nothing", func(p *Plan) { p.Steps[2].Needs = nil }, "review", 3},
		{"edit without review", func(p *Plan) { p.Steps[2].Needs = []string{"ui"} }, "unreviewed", 2},
		{"same file, no order", func(p *Plan) {
			p.Steps[1].Needs, p.Steps[1].Paths = nil, []string{"UI/Report.js"}
		}, "overlap", 2},
		{"file inside a declared folder", func(p *Plan) {
			p.Steps[1].Needs, p.Steps[0].Paths = nil, []string{`tests\`}
		}, "overlap", 2},
		{"too many unclear items", func(p *Plan) { p.Unclear = slices.Repeat([]string{"What format?"}, 9) }, "unclear", 0},
		{"credential in unclear", func(p *Plan) { p.Unclear = []string{"Is password=hunter2secret still valid?"} }, "unclear", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := reportPlan()
			tc.change(&p)
			problems := p.Problems()
			found := slices.ContainsFunc(problems, func(got PlanProblem) bool { return got.Code == tc.code && got.Step == tc.step })
			if !found || p.Validate() == nil {
				t.Fatalf("want %s at step %d, got %+v", tc.code, tc.step, problems)
			}
			for _, got := range problems {
				if strings.Contains(got.Message, "hunter2") || strings.Contains(got.Message, "abcdef123456") || strings.Contains(got.Message, "gemini") {
					t.Fatalf("message repeats entered text: %q", got.Message)
				}
			}
		})
	}
}

func TestPlanOverlapNeedsAnOrder(t *testing.T) {
	// The same file in two steps is fine when one waits for the other,
	// directly or through a step in between.
	p := reportPlan()
	p.Steps[1].Paths = []string{"ui/report.js"}
	if problems := p.Problems(); len(problems) != 0 {
		t.Fatalf("ordered overlap: %+v", problems)
	}
	p = Plan{Steps: []PlanStep{
		{ID: "a", Kind: "edit", Specialty: "ui", Tool: "codex", Goal: "First", Output: "Done", Paths: []string{"ui/report.js"}},
		{ID: "b", Kind: "edit", Specialty: "tests", Tool: "codex", Goal: "Second", Output: "Done", Needs: []string{"a"}},
		{ID: "c", Kind: "edit", Specialty: "ui", Tool: "codex", Goal: "Third", Output: "Done", Paths: []string{"ui/report.js"}, Needs: []string{"b"}},
		{ID: "r", Kind: "review", Specialty: "review", Tool: "claude", Goal: "Review", Output: "Verdict", Needs: []string{"a", "b", "c"}},
	}}
	if problems := p.Problems(); len(problems) != 0 {
		t.Fatalf("overlap ordered through another step: %+v", problems)
	}
	p.Steps[2].Needs = nil
	if got := codes(p.Problems()); !slices.Equal(got, []string{"overlap"}) {
		t.Fatalf("unordered overlap: %v", got)
	}
	// A review writes nothing, so its paths never conflict.
	p = reportPlan()
	p.Steps[2].Paths = []string{"ui/report.js"}
	if problems := p.Problems(); len(problems) != 0 {
		t.Fatalf("review paths: %+v", problems)
	}
}

func TestPlanHash(t *testing.T) {
	p := reportPlan()
	want := p.Hash()
	if len(want) != 64 || want != reportPlan().Hash() {
		t.Fatalf("Hash() = %q", want)
	}
	same := reportPlan()
	same.Steps[0].Goal = "  " + same.Steps[0].Goal + "\n"
	same.Steps[0].Paths = []string{`.\ui\report.js`, "ui/report.js"}
	same.Steps[2].Needs = []string{"tests", "ui", "ui"}
	same.Unclear = append(same.Unclear, "  ")
	if same.Hash() != want {
		t.Fatal("spacing, path style or dependency order changed the hash")
	}
	for name, change := range map[string]func(*Plan){
		"tool":       func(p *Plan) { p.Steps[0].Tool = "claude" },
		"specialty":  func(p *Plan) { p.Steps[0].Specialty = "general" },
		"goal":       func(p *Plan) { p.Steps[0].Goal += "." },
		"check":      func(p *Plan) { p.Steps[0].Check = "" },
		"dependency": func(p *Plan) { p.Steps[2].Needs = []string{"tests"} },
		"path":       func(p *Plan) { p.Steps[0].Paths = nil },
		"step order": func(p *Plan) { slices.Reverse(p.Steps) },
		"removal":    func(p *Plan) { p.Steps = p.Steps[:2] },
	} {
		changed := reportPlan()
		change(&changed)
		if changed.Hash() == want {
			t.Errorf("changing the %s kept the approved hash", name)
		}
	}
}

func TestParsePlan(t *testing.T) {
	raw, err := json.Marshal(reportPlan())
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParsePlan(raw)
	if err != nil || p.Hash() != reportPlan().Hash() || len(p.Problems()) != 0 {
		t.Fatalf("ParsePlan() = %+v, %v", p, err)
	}
	// Omitted lists decode as empty, not as an error.
	p, err = ParsePlan([]byte(`{"steps":[{"id":"ui","kind":"edit","goal":"Add a button","specialty":"ui","tool":"codex","output":"A button"}]}`))
	if err != nil || len(p.Steps) != 1 || p.Steps[0].Needs == nil || p.Unclear == nil {
		t.Fatalf("minimal plan = %+v, %v", p, err)
	}
	if got := codes(p.Problems()); !slices.Equal(got, []string{"unreviewed"}) {
		t.Fatalf("minimal plan problems = %v", got)
	}
	for name, raw := range map[string]string{
		"empty":         "",
		"not an object": `[{"id":"ui"}]`,
		"unknown field": `{"steps":[],"owner":"dev"}`,
		"step field":    `{"steps":[{"id":"ui","command":"rm -rf ."}]}`,
		"duplicate key": `{"steps":[],"steps":[]}`,
		"case variant":  `{"steps":[{"id":"ui","ID":"other"}]}`,
		"two values":    `{"steps":[]} {"steps":[]}`,
		"wrong type":    `{"steps":[{"id":7}]}`,
		"too large":     `{"steps":[],"unclear":["` + strings.Repeat("x", 33<<10) + `"]}`,
	} {
		if _, err := ParsePlan([]byte(raw)); err == nil {
			t.Errorf("ParsePlan accepted %s", name)
		} else if strings.Contains(err.Error(), "owner") || strings.Contains(err.Error(), "rm -rf") {
			t.Errorf("%s error repeats entered text: %v", name, err)
		}
	}
}

func TestPlanOrderRejects(t *testing.T) {
	for name, change := range map[string]func(*Plan){
		"cycle":         func(p *Plan) { p.Steps[0].Needs = []string{"review"} },
		"unknown need":  func(p *Plan) { p.Steps[0].Needs = []string{"api"} },
		"duplicate ids": func(p *Plan) { p.Steps[1].ID = "ui" },
		"bad id":        func(p *Plan) { p.Steps[0].ID = "" },
	} {
		p := reportPlan()
		change(&p)
		if order, ok := p.Order(); ok {
			t.Errorf("%s: Order() = %v", name, order)
		}
	}
}

func TestPlanCycleNamesTheLoop(t *testing.T) {
	// The review waits behind the loop but is not part of it.
	p := reportPlan()
	p.Steps[0].Needs = []string{"tests"}
	problems := p.Problems()
	if len(problems) != 1 || problems[0].Code != "cycle" || !strings.Contains(problems[0].Message, "Steps 1, 2 depend") {
		t.Fatalf("Problems() = %+v", problems)
	}
}
