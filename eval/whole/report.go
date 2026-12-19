package whole

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
)

func sum(a, b *float64) *float64 {
	if a == nil || b == nil {
		return nil
	}
	v := *a + *b
	return &v
}
func (r *Result) measure(first, total int) {
	r.CostUSD = new(float64)
	for _, t := range r.Turns {
		r.CostUSD = sum(r.CostUSD, t.CostUSD)
	}
	r.Correct = r.Status == "passed"
	r.OnTime = (r.Correct || r.Status == "incorrect") && r.FirstMS > 0 && r.FirstMS <= float64(first) && r.TotalMS <= float64(total)
	r.Success = r.Correct && r.OnTime
}

func p95(d []float64) *float64 {
	if len(d) == 0 {
		return nil
	}
	slices.Sort(d)
	return &d[len(d)-1-len(d)/20]
}

// Display titles are part of the versioned public suite. Never take them
// from an uploaded report or from a provider's response.
var titles = map[string]string{
	"code-01": "Free shipping threshold", "code-02": "Pagination offset",
	"code-03": "Credential time window", "code-04": "Quota admission",
	"code-05": "Queue batch size", "code-06": "Discount rounding",
	"code-07": "Overlapping bookings", "code-08": "Cache expiry",
	"code-09": "HTTP retry limits", "code-10": "Whole percentages",
	"code-11": "Grid bounds", "code-12": "Time buckets",
	"invoice-01": "Invoice and order numbers", "invoice-02": "Euro amount and dates",
	"invoice-03": "Previous balance", "invoice-04": "Discount in yen",
	"invoice-05": "Tax and net amount", "invoice-06": "French invoice",
	"invoice-07": "Invoice with zero balance", "invoice-08": "VAT included",
	"invoice-09": "Revised estimate", "invoice-10": "Subtotal and tax",
	"invoice-11": "Credit invoice", "invoice-12": "Optional renewal",
}

func (r *Report) summarize() {
	for i := range r.Rows {
		r.Rows[i].Title = titles[r.Rows[i].Task]
	}
	for i, side := range []*Score{&r.Candidate, &r.Baseline} {
		*side = Score{Name: side.Name, Tasks: len(r.Rows), TotalUSD: new(float64)}
		var first, total []float64
		for j := range r.Rows {
			p := &r.Rows[j]
			s := &p.Candidate
			if i == 1 {
				s = &p.Baseline
			}
			s.measure(r.FirstMS, r.TotalMS)
			if s.Correct {
				side.Correct++
			}
			if s.OnTime {
				side.OnTime++
			}
			if s.Success {
				side.Successful++
			}
			side.Calls += len(s.Turns)
			side.Edits += s.Edits
			side.TotalUSD = sum(side.TotalUSD, s.CostUSD)
			if s.FirstMS > 0 {
				first = append(first, s.FirstMS)
			}
			if s.Status != "skipped" {
				total = append(total, s.TotalMS)
			}
		}
		side.P95FirstMS, side.P95TotalMS = p95(first), p95(total)
		if side.TotalUSD != nil && side.Successful > 0 {
			cost := *side.TotalUSD / float64(side.Successful)
			side.PerSuccessUSD = &cost
		}
	}
	failed := 0
	for i := range r.Checks {
		c := &r.Checks[i]
		c.Result.measure(r.FirstMS, r.TotalMS)
		d := controls[i]
		c.Expected = d.expected
		c.Passed = c.Result.Status == d.expected && c.Result.Edits == d.edits && len(c.Result.Turns) == d.turns
		if !c.Passed {
			failed++
		}
	}
	switch {
	case r.Stopped != "":
		r.Finding = "Run stopped early. Unfinished tasks count as failures. Resolve the stop before comparing results."
	case failed > 0:
		r.Finding = "A recovery check failed. Review the affected action before relying on this tool loop."
	case r.Simulated:
		same := true
		for _, p := range r.Rows {
			if p.Candidate.Status != p.Baseline.Status || p.Candidate.Success != p.Baseline.Success {
				same = false
			}
		}
		if !same || r.Candidate.Successful != 22 {
			r.Finding = "The local run differed from the expected 22 successes on each path. Review failed tasks and timing."
		} else {
			r.Finding = "Both paths finished 22 of 24 tasks correctly and on time. The graders caught a wrong edit and an incorrect invoice on each path."
		}
	default:
		r.Finding = fmt.Sprintf("%s finished %d of %d tasks correctly and on time. %s finished %d. Review differences before changing routes.", r.Candidate.Name, r.Candidate.Successful, len(r.Rows), r.Baseline.Name, r.Baseline.Successful)
	}
}

var namePattern = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9_-]{0,63}$")
var invalidReport = errors.New("Open a complete Whole tasks JSON report exported by LLMR. Check the version, tasks and turn details.")

// Review reconstructs the score and display copy from bounded, typed evidence.
// An imported report is self-reported. No configuration is read or applied.
func Review(r Report) (Report, error) {
	tasks := suite()
	if r.Schema != Schema || len(r.Rows) != len(tasks) || !namePattern.MatchString(r.Candidate.Name) || !namePattern.MatchString(r.Baseline.Name) || r.Candidate.Name == r.Baseline.Name ||
		r.FirstMS < 1 || r.FirstMS > r.TotalMS || r.TotalMS > 600000 || r.MaxTokens < 16 || r.MaxTokens > 8192 || r.CapMicro < 0 || r.CeilingMicro < 0 || r.CeilingMicro > r.CapMicro {
		return Report{}, invalidReport
	}
	switch r.Stopped {
	case "", "authorization", "rate_limit", "bounds", "usage", "canceled":
	default:
		return Report{}, invalidReport
	}
	if r.Simulated && len(r.Checks) != len(controls) || !r.Simulated && len(r.Checks) != 0 {
		return Report{}, invalidReport
	}
	stopped := false
	usageStop := false
	for i, p := range r.Rows {
		if p.Task != tasks[i].ID || p.Family != tasks[i].Family || !r.valid(p.Candidate, p.Family) || !r.valid(p.Baseline, p.Family) {
			return Report{}, invalidReport
		}
		order := [2]Result{p.Candidate, p.Baseline}
		for offset := range order {
			result := order[(i+offset)%2]
			if stopped && result.Status != "skipped" {
				return Report{}, invalidReport
			}
			if result.Status == "usage" {
				usageStop = true
			}
			if result.Status == "skipped" || result.Status == "usage" {
				stopped = true
			}
		}
	}
	if (r.Stopped == "usage") != usageStop {
		return Report{}, invalidReport
	}
	for i, check := range r.Checks {
		if check.ID != controls[i].id || !r.valid(check.Result, "code") {
			return Report{}, invalidReport
		}
	}
	r.summarize()
	return r, nil
}

func (r Report) valid(v Result, family string) bool {
	actions := []string{"read", "edit", "finish"}
	if family == "invoice" {
		actions = []string{"invoice"}
	}
	n := len(v.Turns)
	if v.Turns == nil || n > len(actions) || v.Edits < 0 || v.Edits > 1 || v.Edits > 0 && n < 2 ||
		v.FirstMS < 0 || v.FirstMS > v.TotalMS || v.TotalMS > 3600000 {
		return false
	}
	// Individual timestamps are truncated to microseconds. The full task
	// includes unmeasured local work, so it may be longer but never shorter.
	var turnMS float64
	for i, t := range v.Turns {
		if t.Action != actions[i] || t.FirstMS < 0 || t.FirstMS > t.TotalMS || t.TotalMS > 3600000 ||
			t.Input < 0 || t.Input > inputBound || t.Output < 0 || t.Output > r.MaxTokens ||
			t.CostUSD != nil && (*t.CostUSD < 0 || *t.CostUSD > 20000 || math.IsNaN(*t.CostUSD)) || i < n-1 && !t.Complete {
			return false
		}
		turnMS += t.TotalMS
		if i == 0 && ((t.FirstMS == 0) != (v.FirstMS == 0) || v.FirstMS+.001 < t.FirstMS) {
			return false
		}
		if (v.Status == "passed" || v.Status == "incorrect") && t.FirstMS == 0 {
			return false
		}
	}
	if v.TotalMS+.001 < turnMS || n == 0 && v.FirstMS != 0 {
		return false
	}
	switch v.Status {
	case "passed", "incorrect":
		return n == len(actions) && v.Turns[n-1].Complete && v.FirstMS > 0 && (family != "code" || v.Edits == 1)
	case "duplicate":
		return v.Edits == 1 && n == 3
	case "interrupted":
		return n > 0
	case "skipped":
		return r.Stopped != "" && n == 0 && v.TotalMS == 0
	case "usage":
		return r.Stopped == "usage" && n > 0
	case "failed", "deadline", "invalid":
		return true
	}
	return false
}
