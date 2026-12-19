package lab

import (
	"encoding/json"
	"fmt"
	"testing"
)

// Exercise the largest supported development matrix. Repeating synthetic
// grades stresses the implementation without implying independent evidence.
func BenchmarkMatch1200(b *testing.B) {
	src := ExampleSource()
	src.Tasks = 1200
	src.Models = append(src.Models, Model{ID: "duplicate", Label: "Second reference"})
	rows := make([]Case, 0, src.Tasks)
	for range 4 {
		for _, c := range Example() {
			c.Task = fmt.Sprintf("task-%04d", len(rows))
			c.Group = c.Task
			c.Results["duplicate"] = c.Results[src.Models[0].ID]
			rows = append(rows, c)
		}
	}
	s := Scenario{ID: src.ID}
	f, err := MatchTemplate(src, s, rows)
	if err != nil {
		b.Fatal(err)
	}
	f.Router, f.Version = "Control", "1"
	zero := 0
	for i := range f.Decisions {
		d := &f.Decisions[i]
		d.Status, d.Model = "routed", f.Models[1]
		d.DecisionMS, d.DecisionUSD, d.ExtraCalls = num(0), num(0), &zero
	}
	raw, err := json.Marshal(f)
	if err != nil {
		b.Fatal(err)
	}
	for _, req := range []MatchRequest{
		{Scenario: s, Candidate: "rules", Baseline: "reference", BudgetUSD: num(1)},
		{Scenario: s, Candidate: "rules", Baseline: "import", FileJSON: string(raw), BudgetUSD: num(1)},
		{Scenario: s, Candidate: "learned", Baseline: "fixed", BudgetUSD: num(1)},
	} {
		b.Run(req.Candidate+"-"+req.Baseline, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				r, err := Match(b.Context(), src, req, rows)
				if err != nil || len(r.Rows) != src.Tasks || r.Budget == nil {
					b.Fatal("incomplete comparison", err)
				}
			}
		})
	}
}
