package collab

import (
	"math"
	"strings"
	"testing"
)

func TestTaskSwitchesLead(t *testing.T) {
	team := []Candidate{{Role: "performance"}, {Role: "ui"}, {Role: "architecture"}, {Role: "tests"}}
	for _, tc := range []struct {
		prompt, file, task string
		index              int
	}{
		{"Design a responsive checkout screen", "", "ui", 1},
		{"Improve the profile page layout", "", "ui", 1},
		{"Fix the navbar on mobile", "", "ui", 1},
		{"Speed up the dashboard", "", "performance", 0},
		{"Investigate render optimisation", "", "performance", 0},
		{"Write tests for the review panel", "", "tests", 3},
		{"Plan module boundaries", "page.tsx", "architecture", 2},
		{"Design a service", "", "architecture", 2},
		{"Fix this", "ui/App.TSX", "ui", 1},
		{"Fix this", "ui/App.spec.tsx", "tests", 3},
		{"Fix this", `C:\app\__tests__\render.tsx`, "tests", 3},
		{"Fix the builder in the latest preview", "go.mod", "general", 0},
	} {
		t.Run(tc.prompt+tc.file, func(t *testing.T) {
			d, err := Select(tc.prompt, tc.file, team)
			if err != nil || d.Task != tc.task || d.Lead != tc.index {
				t.Fatalf("Select() = %+v, %v", d, err)
			}
		})
	}
	team = []Candidate{{Role: "general"}, {Role: "review"}}
	for _, prompt := range []string{"Review this design", "Audit the architecture"} {
		d, err := Select(prompt, "", team)
		if err != nil || d.Task != "review" || d.Lead != 1 {
			t.Fatalf("Select(%q) = %+v, %v", prompt, d, err)
		}
	}
}

func TestRankingAndReasons(t *testing.T) {
	low, high := int64(0), int64(200)
	for _, tc := range []struct {
		name   string
		team   []Candidate
		index  int
		phrase string
	}{
		{"single", []Candidate{{Role: "general"}}, 0, "only"},
		{"role fit before readiness", []Candidate{{Role: "general", Ready: true}, {Role: "ui"}}, 1, "matches"},
		{"general fallback", []Candidate{{Role: "tests"}, {Role: "general"}}, 1, "general role"},
		{"readiness before spend", []Candidate{{Role: "ui", CostNano: &low}, {Role: "ui", Ready: true, CostNano: &high}}, 1, "verified reply"},
		{"known before unknown", []Candidate{{Role: "ui", LatencyMS: 1}, {Role: "ui", CostNano: &high}}, 1, "estimate is known"},
		{"bound before latency", []Candidate{{Role: "ui", LatencyMS: 1, CostNano: &high}, {Role: "ui", CostNano: &low}}, 1, "lower estimated"},
		{"measured before unknown", []Candidate{{Role: "ui", LatencyMS: math.NaN()}, {Role: "ui", LatencyMS: 20}}, 1, "recorded response"},
		{"measured time before favorite", []Candidate{{Role: "ui", LatencyMS: 100, Favorite: true}, {Role: "ui", LatencyMS: 20}}, 1, "lower measured"},
		{"favorite", []Candidate{{Role: "ui"}, {Role: "ui", Favorite: true}}, 1, "favorite"},
		{"tie", []Candidate{{ID: "z", Role: "ui"}, {ID: "a", Role: "ui"}}, 0, "order in the group"},
		{"closest competitor", []Candidate{{Role: "tests"}, {Role: "ui", Ready: true, CostNano: &high}, {Role: "ui", Ready: true, CostNano: &low}, {Role: "ui"}}, 2, "lower estimated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := 0; i < 10; i++ {
				d, err := Select("Fix this layout", "", tc.team)
				if err != nil || d.Lead != tc.index || !strings.Contains(d.Reason, tc.phrase) || strings.ContainsAny(d.Reason, ":;") {
					t.Fatalf("Select() = %+v, %v", d, err)
				}
			}
		})
	}
}

func TestInvalidInput(t *testing.T) {
	for _, role := range []string{"", "UI", " frontend", "security"} {
		if ValidRole(role) {
			t.Fatalf("ValidRole(%q) = true", role)
		}
		if _, err := Select("", "", []Candidate{{Role: "general"}, {Role: role}}); err == nil {
			t.Fatalf("Select accepted role %q", role)
		}
	}
	if _, err := Select("", "", nil); err == nil {
		t.Fatal("Select accepted an empty candidate list")
	}
}
