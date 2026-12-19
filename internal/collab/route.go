// Package collab selects a coding lead from the connections chosen by the user.
package collab

import (
	"errors"
	"fmt"
	"math"
	"path"
	"strings"
	"unicode"
)

type Candidate struct {
	ID, Role        string
	Ready, Favorite bool
	LatencyMS       float64
	CostNano        *int64
}

type Decision struct {
	Lead         int
	Task, Reason string
}

func ValidRole(role string) bool {
	switch role {
	case "general", "ui", "performance", "tests", "architecture", "review":
		return true
	}
	return false
}

// Higher scores describe a requested action. Lower scores describe the subject
// of that action, so "write tests for the UI" routes to the tests specialist.
// At equal strength the earliest cue in the prompt wins.
var taskCues = []struct {
	role   string
	weight int
	words  []string
}{
	{"tests", 5, []string{"write tests", "write unit tests", "write integration tests", "add tests", "create tests", "generate tests", "add a test", "write a test", "add test coverage"}},
	{"tests", 4, []string{"test coverage", "regression tests", "test suite", "unit tests", "integration tests", "unit test", "integration test"}},
	{"review", 5, []string{"review", "audit", "critique", "code review", "look for bugs"}},
	{"performance", 5, []string{"optimize", "optimise", "optimizing", "optimising", "optimization", "optimisation", "speed up", "make faster", "reduce latency", "profile the query", "profile the code", "bottleneck", "bottlenecks", "improve performance"}},
	{"tests", 2, []string{"test", "tests", "testing", "coverage", "assertion", "assertions", "mock", "fixtures"}},
	{"architecture", 3, []string{"architecture", "architect", "system design", "design a system", "design the system", "data model", "module boundaries", "refactor", "refactoring", "schema", "architectural"}},
	{"ui", 3, []string{"ui", "ux", "css", "html", "layout", "frontend", "front end", "interface design", "button", "dashboard", "responsive", "stylesheet", "web page", "webpage", "user interface", "screen", "component styling", "dark mode", "navbar", "sidebar", "typography", "accessibility", "profile page", "mobile view", "color contrast", "spacing"}},
	{"performance", 3, []string{"performance", "latency", "throughput", "slow", "slower", "memory usage", "benchmark", "profiling", "faster", "caching"}},
	{"architecture", 1, []string{"design"}},
}

func classify(prompt, filePath string) string {
	words := strings.FieldsFunc(strings.ToLower(prompt), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	normalized := " " + strings.Join(words, " ") + " "
	role, weight, first := "", 0, len(normalized)
	for _, cue := range taskCues {
		for _, phrase := range cue.words {
			pos := strings.Index(normalized, " "+phrase+" ")
			if pos >= 0 && (cue.weight > weight || cue.weight == weight && pos < first) {
				role, weight, first = cue.role, cue.weight, pos
			}
		}
	}
	if role != "" {
		return role
	}

	filePath = strings.ToLower(strings.ReplaceAll(filePath, "\\", "/"))
	base := path.Base(filePath)
	for _, part := range strings.Split(filePath, "/") {
		switch part {
		case "tests", "test", "__tests__", "spec":
			return "tests"
		}
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	if strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") ||
		strings.HasSuffix(stem, ".spec") || strings.HasPrefix(stem, "test_") {
		return "tests"
	}
	switch path.Ext(base) {
	case ".css", ".scss", ".sass", ".html", ".jsx", ".tsx", ".vue", ".svelte":
		return "ui"
	}
	return "general"
}

func roleFit(role, task string) int {
	if role == task {
		return 2
	}
	if role == "general" {
		return 1
	}
	return 0
}

// compare ranks the first candidate against the second and explains the first
// difference. The caller puts the winner first when requesting an explanation.
func compare(a, b Candidate, task string) (int, string) {
	if af, bf := roleFit(a.Role, task), roleFit(b.Role, task); af != bf {
		if a.Role == "general" && task != "general" {
			return af - bf, "The general role covers this task when its specialist is unavailable."
		}
		return af - bf, "Its assigned role matches the " + task + " task."
	}
	if a.Ready != b.Ready {
		if a.Ready {
			return 1, "This connection has returned a verified reply."
		}
		return -1, ""
	}
	ac, bc := a.CostNano, b.CostNano
	ak, bk := ac != nil && *ac >= 0, bc != nil && *bc >= 0
	if ak != bk {
		if ak {
			return 1, "Its API cost estimate is known."
		}
		return -1, ""
	}
	if ak && *ac != *bc {
		if *ac < *bc {
			return 1, "It has the lower estimated API cost."
		}
		return -1, ""
	}
	al, bl := a.LatencyMS, b.LatencyMS
	ak, bk = al > 0 && !math.IsInf(al, 0), bl > 0 && !math.IsInf(bl, 0)
	if ak != bk {
		if ak {
			return 1, "It has a recorded response time."
		}
		return -1, ""
	}
	if ak && al != bl {
		if al < bl {
			return 1, "It has the lower measured response time."
		}
		return -1, ""
	}
	if a.Favorite != b.Favorite {
		if a.Favorite {
			return 1, "You marked this connection as a favorite."
		}
		return -1, ""
	}
	return 0, "Equally ranked models use their order in the group."
}

func Select(prompt, path string, candidates []Candidate) (Decision, error) {
	if len(candidates) == 0 {
		return Decision{}, errors.New("select at least one connection")
	}
	task := classify(prompt, path)
	best, second := 0, -1
	for i, c := range candidates {
		if !ValidRole(c.Role) {
			return Decision{}, fmt.Errorf("invalid role %q for connection %d", c.Role, i+1)
		}
		if i == 0 {
			continue
		}
		if rank, _ := compare(c, candidates[best], task); rank > 0 {
			second, best = best, i
		} else if second < 0 {
			second = i
		} else if rank, _ := compare(c, candidates[second], task); rank > 0 {
			second = i
		}
	}
	reason := "This is the only selected connection."
	if second >= 0 {
		_, reason = compare(candidates[best], candidates[second], task)
	}
	return Decision{Lead: best, Task: task, Reason: reason}, nil
}
