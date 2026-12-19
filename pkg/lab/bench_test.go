package lab

import (
	"fmt"
	"testing"
)

// Time the selection kernel separately from grouped fitting. These measurements
// exclude feature extraction, protocol processing, scheduling and network I/O.
func BenchmarkSelectors(b *testing.B) {
	src, rows := ExampleSource(), Example()
	s := Scenario{ID: "sample", FirstMS: src.FirstMS, TotalMS: src.TotalMS}
	arms := train(rows, []string{"sample_ref", "sample_small", "sample_mid"}, s)
	b.Run("rules", func(b *testing.B) {
		n := 0
		for b.Loop() {
			_ = measured(arms, rows[n].Family, s.RouterUSD)
			n = (n + 1) % len(rows)
		}
	})
	b.Run("learned", func(b *testing.B) {
		n := 0
		for b.Loop() {
			c := rows[n]
			_, _ = learned(arms, query{c.Family, c.X, c.Checks}, s)
			n = (n + 1) % len(rows)
		}
	})
}

func BenchmarkReplay(b *testing.B) {
	for _, n := range []int{300, 1200} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			src, rows := ExampleSource(), Example()
			if n == 1200 {
				src.Models = append(src.Models, Model{"fourth", "Fourth"})
				src.Tasks = n
				for len(rows) < n {
					rows = append(rows, Example()...)
				}
				for i := range rows {
					rows[i].Task = fmt.Sprint(i)
					rows[i].Group = rows[i].Task
					rows[i].Results["fourth"] = rows[i].Results["sample_ref"]
				}
			}
			for b.Loop() {
				if _, err := Replay(b.Context(), src, Scenario{ID: src.ID}, rows); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
