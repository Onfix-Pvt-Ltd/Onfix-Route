package collab

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"llmr.local/internal/strictjson"
)

// A plan splits one ticket into a few steps that run one at a time.
// Specialty says what kind of work a step is. Tool says which installed
// coding tool does it. Keep them separate: a person can move a step to the
// other tool without changing what the step is.
const (
	MaxPlanSteps = 6
	maxPlanBytes = 32 << 10
	maxPlanPaths = 12
	maxUnclear   = 8
)

type PlanStep struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Goal      string   `json:"goal"`
	Specialty string   `json:"specialty"`
	Tool      string   `json:"tool"`
	Output    string   `json:"output"`
	Check     string   `json:"check"`
	Paths     []string `json:"paths"`
	Needs     []string `json:"needs"`
}

// Unclear lists requirements the planner could not pin down. They are for a
// person to read before approval. No rule depends on them.
type Plan struct {
	Steps   []PlanStep `json:"steps"`
	Unclear []string   `json:"unclear"`
}

// Step is the 1-based position in the plan, or 0 for the plan as a whole.
// Messages name steps by position because an ID can itself be the problem.
type PlanProblem struct {
	Step    int    `json:"step"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func ValidTool(tool string) bool { return tool == "codex" || tool == "claude" }

// ParsePlan decodes one strict JSON plan and rejects unknown or duplicate
// fields. It does not judge the plan. Call Problems before showing it.
func ParsePlan(raw []byte) (Plan, error) {
	if len(raw) == 0 || len(raw) > maxPlanBytes {
		return Plan{}, errors.New("the plan is empty or larger than 32 KiB")
	}
	var p Plan
	if strictjson.Decode(raw, &p) != nil {
		return Plan{}, errors.New("the plan is not one JSON object with the expected fields")
	}
	return p.Normalize(), nil
}

// Normalize trims text and puts paths and dependencies in a fixed form, so
// two plans that mean the same thing compare and hash the same.
func (p Plan) Normalize() Plan {
	out := Plan{Steps: make([]PlanStep, len(p.Steps)), Unclear: []string{}}
	for i, s := range p.Steps {
		s.ID, s.Kind, s.Goal = strings.TrimSpace(s.ID), strings.TrimSpace(s.Kind), strings.TrimSpace(s.Goal)
		s.Specialty, s.Tool = strings.TrimSpace(s.Specialty), strings.TrimSpace(s.Tool)
		s.Output, s.Check = strings.TrimSpace(s.Output), strings.TrimSpace(s.Check)
		s.Paths = uniqueSorted(s.Paths, planPath)
		s.Needs = uniqueSorted(s.Needs, strings.TrimSpace)
		out.Steps[i] = s
	}
	for _, note := range p.Unclear {
		if note = strings.TrimSpace(note); note != "" {
			out.Unclear = append(out.Unclear, note)
		}
	}
	return out
}

func uniqueSorted(in []string, clean func(string) string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = clean(v); v != "" {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Declared paths only feed the overlap rule. They never grant file access.
func planPath(raw string) string {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/")
	if raw == "" {
		return ""
	}
	return path.Clean(raw)
}

func validPlanPath(p string) bool {
	return p != "." && p != ".." && !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "../") &&
		!strings.Contains(p, ":") && planLine(p, 200)
}

// Windows paths ignore case, and a folder overlaps every file inside it.
func pathsOverlap(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func planLine(text string, limit int) bool {
	return utf8.RuneCountInString(text) <= limit && SafeTransfer(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	})
}

func planID(id string) bool {
	if id == "" || len(id) > 24 || id[0] < 'a' || id[0] > 'z' {
		return false
	}
	for _, c := range []byte(id) {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// Hash identifies exactly what a person approved. Changing a step, its tool
// or a dependency gives a different value, so an old approval cannot start
// an edited plan.
func (p Plan) Hash() string {
	raw, _ := json.Marshal(p.Normalize())
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// planOrder walks the plan in its written order, except that a step waits
// for everything it needs. Stuck holds the steps that can never start.
func planOrder(steps []PlanStep, index map[string]int) (order, stuck []int) {
	done := make([]bool, len(steps))
	for len(order) < len(steps) {
		next := -1
		for i, s := range steps {
			if done[i] {
				continue
			}
			ready := true
			for _, need := range s.Needs {
				if j, ok := index[need]; !ok || !done[j] {
					ready = false
					break
				}
			}
			if ready {
				next = i
				break
			}
		}
		if next < 0 {
			break
		}
		done[next] = true
		order = append(order, next)
	}
	for i := range steps {
		if !done[i] {
			stuck = append(stuck, i)
		}
	}
	return order, stuck
}

// onCycle reports whether a step reaches itself through its dependencies.
// Every dependency must already resolve to a step in the index.
func onCycle(steps []PlanStep, index map[string]int, start int) bool {
	seen := make([]bool, len(steps))
	var visit func(int) bool
	visit = func(i int) bool {
		for _, need := range steps[i].Needs {
			j := index[need]
			if j == start {
				return true
			}
			if !seen[j] {
				seen[j] = true
				if visit(j) {
					return true
				}
			}
		}
		return false
	}
	return visit(start)
}

// Order lists step IDs in the sequence a one-at-a-time runner uses. It
// reports false when the IDs or dependencies allow no such sequence.
func (p Plan) Order() ([]string, bool) {
	p = p.Normalize()
	index := map[string]int{}
	for i, s := range p.Steps {
		if _, dup := index[s.ID]; dup || !planID(s.ID) {
			return nil, false
		}
		index[s.ID] = i
	}
	order, stuck := planOrder(p.Steps, index)
	if len(stuck) > 0 {
		return nil, false
	}
	ids := make([]string, len(order))
	for i, at := range order {
		ids[i] = p.Steps[at].ID
	}
	return ids, true
}

// Validate returns the first problem, for callers that only need yes or no.
func (p Plan) Validate() error {
	if problems := p.Problems(); len(problems) > 0 {
		return errors.New(problems[0].Message)
	}
	return nil
}

// Problems applies every fixed rule and returns all findings in plan order.
// The rules need no model call and give the same answer every time. An
// empty result means the plan may be shown for approval.
func (p Plan) Problems() []PlanProblem {
	p = p.Normalize()
	var out []PlanProblem
	add := func(step int, code, format string, args ...any) {
		out = append(out, PlanProblem{step, code, fmt.Sprintf(format, args...)})
	}
	if len(p.Steps) == 0 || len(p.Steps) > MaxPlanSteps {
		add(0, "size", "A plan needs at least one edit step and one review step, and at most %d steps.", MaxPlanSteps)
		return out
	}
	if len(p.Unclear) > maxUnclear {
		add(0, "unclear", "List at most %d unclear requirements.", maxUnclear)
	}
	for _, note := range p.Unclear {
		if !planLine(note, 300) {
			add(0, "unclear", "Keep each unclear requirement to one line of up to 300 characters, with no credentials or hidden characters.")
			break
		}
	}

	index := map[string]int{}
	ids, kinds := true, true
	for i, s := range p.Steps {
		n := i + 1
		if !planID(s.ID) {
			add(n, "id", "Step %d needs a short ID: lowercase letters, digits and hyphens, starting with a letter.", n)
			ids = false
		} else if first, dup := index[s.ID]; dup {
			add(n, "id", "Step %d reuses the ID of step %d.", n, first+1)
			ids = false
		} else {
			index[s.ID] = i
		}
		if s.Kind != "edit" && s.Kind != "review" {
			add(n, "kind", "Step %d must be an edit or a review.", n)
			kinds = false
		}
		if !ValidRole(s.Specialty) {
			add(n, "specialty", "Step %d needs a specialty: general, ui, performance, tests, architecture or review.", n)
		}
		if !ValidTool(s.Tool) {
			add(n, "tool", "Step %d needs a tool: Codex or Claude Code.", n)
		}
		if s.Goal == "" || !planLine(s.Goal, 400) {
			add(n, "goal", "Step %d needs a one-line goal of up to 400 characters, with no credentials or hidden characters.", n)
		}
		if s.Output == "" || !planLine(s.Output, 400) {
			add(n, "output", "Step %d needs a one-line expected output of up to 400 characters, with no credentials or hidden characters.", n)
		}
		if s.Check != "" && s.Kind == "review" {
			add(n, "check", "Step %d is a review, so it cannot have a local check. Put the check on an edit step.", n)
		} else if !planLine(s.Check, 500) {
			add(n, "check", "Step %d needs a check of one visible line, up to 500 characters, with no credentials.", n)
		}
		if len(s.Paths) > maxPlanPaths {
			add(n, "paths", "Step %d lists more than %d paths.", n, maxPlanPaths)
		} else if slices.ContainsFunc(s.Paths, func(item string) bool { return !validPlanPath(item) }) {
			add(n, "paths", "Step %d lists a path that is not a relative path inside the project.", n)
		}
	}
	if !ids {
		return out
	}

	resolved := true
	for i, s := range p.Steps {
		for _, need := range s.Needs {
			if need == s.ID {
				add(i+1, "needs", "Step %d depends on itself.", i+1)
				resolved = false
			} else if _, ok := index[need]; !ok {
				add(i+1, "needs", "Step %d depends on a step that is not in the plan.", i+1)
				resolved = false
			}
		}
	}
	if !resolved {
		return out
	}
	order, stuck := planOrder(p.Steps, index)
	if len(stuck) > 0 {
		// Name the loop itself, not the steps that merely wait behind it.
		var names []string
		for _, at := range stuck {
			if onCycle(p.Steps, index, at) {
				names = append(names, strconv.Itoa(at+1))
			}
		}
		add(0, "cycle", "Steps %s depend on each other in a loop, so they can never start.", strings.Join(names, ", "))
		return out
	}
	if !kinds {
		return out
	}

	// A review covers the edit steps it names directly. With two tools and
	// edits by both, each tool's edits need a review step run by the other.
	reviewed := make([]bool, len(p.Steps))
	for i, s := range p.Steps {
		if s.Kind != "review" {
			continue
		}
		covers := 0
		for _, need := range s.Needs {
			j := index[need]
			if p.Steps[j].Kind != "edit" {
				continue
			}
			covers++
			reviewed[j] = true
			if ValidTool(s.Tool) && s.Tool == p.Steps[j].Tool {
				add(i+1, "review", "Step %d reviews step %d, but the same tool does both. A review must come from the other tool.", i+1, j+1)
			}
		}
		if covers == 0 {
			add(i+1, "review", "Step %d is a review, so it must depend on the edit steps it reviews.", i+1)
		}
	}
	for i, s := range p.Steps {
		if s.Kind == "edit" && !reviewed[i] {
			add(i+1, "unreviewed", "No review step depends on step %d. Every edit needs an independent review.", i+1)
		}
	}

	// reach[i][j] means step i runs after step j because of dependencies.
	// Filling it in run order makes each row complete before it is reused.
	reach := make([][]bool, len(p.Steps))
	for i := range reach {
		reach[i] = make([]bool, len(p.Steps))
	}
	for _, i := range order {
		for _, need := range p.Steps[i].Needs {
			j := index[need]
			reach[i][j] = true
			for k, also := range reach[j] {
				reach[i][k] = reach[i][k] || also
			}
		}
	}
	for j, later := range p.Steps {
		for i, earlier := range p.Steps[:j] {
			if later.Kind != "edit" || earlier.Kind != "edit" || reach[i][j] || reach[j][i] {
				continue
			}
			if shared := sharedPath(earlier.Paths, later.Paths); shared != "" {
				add(j+1, "overlap", "Steps %d and %d both plan to change %s. Make one depend on the other so they run in a known order.", i+1, j+1, shared)
			}
		}
	}
	return out
}

func sharedPath(a, b []string) string {
	for _, x := range a {
		for _, y := range b {
			if validPlanPath(x) && validPlanPath(y) && pathsOverlap(x, y) {
				return x
			}
		}
	}
	return ""
}
