package gateway

import (
	"fmt"
	"strings"
)

const (
	scoreObserved     = "observed"
	scoreMissed       = "missed"
	scoreMissing      = "missing"
	scoreBlocked      = "blocked"
	scoreInconclusive = "inconclusive"
)

func resultStatus(ok bool) string {
	if ok {
		return scoreObserved
	}
	return scoreMissed
}

func (r *ScorecardReport) assess() {
	r.Checks = nil
	r.Verdict = "Keep the current route"
	r.Summary = "These are development results. Check the gaps below before running an independent holdout. No routing changes were made."
	if r.Source.Illustrative {
		r.Summary = "This example uses simulated grades and prices. Select your own development run before drawing conclusions about your models."
	}
	r.add(r.preservation())
	r.add(r.savings(0), r.savings(1))
	m := r.Comparisons[0].Overall
	r.add(ScorecardCheck{Key: "deadlines", Title: "Both deadlines", Status: resultStatus(m.Candidate.OnTime*100 >= 95*m.Tasks),
		Value: fmt.Sprintf("%d/%d on time", m.Candidate.OnTime, m.Tasks), Target: "At least 95%",
		Detail: fmt.Sprintf("First output within %d ms and completion within %d ms. %d tasks were both correct and on time.", r.Scenario.FirstMS, r.Scenario.TotalMS, m.Candidate.Successful),
		Next:   "Review late answers by workload in Head to head."})
	r.add(r.savings(2), r.equalBudget(), r.speed(), r.tasks(), r.onboarding(), r.usability(), r.safety())
	for _, c := range r.Checks {
		if c.Status == scoreBlocked {
			r.Verdict = "Stop and investigate"
			r.Summary = c.Detail + " Resolve the issue and repeat the affected checks before changing traffic."
			return
		}
	}
	if !r.Source.Illustrative {
		for _, c := range r.Checks {
			if c.Status == scoreMissed {
				r.Summary = c.Title + " missed its target. " + c.Next + " The current route is unchanged."
				return
			}
		}
	}
}
func (r *ScorecardReport) add(checks ...ScorecardCheck) { r.Checks = append(r.Checks, checks...) }

func (r *ScorecardReport) preservation() ScorecardCheck {
	c := r.Comparisons[0]
	worst := c.Bounds[0]
	delta := c.Overall.AccuracyDelta
	for i, f := range c.Families {
		if b := c.Bounds[i+1]; b.Lower < worst.Lower {
			worst = b
		}
		delta = min(delta, f.AccuracyDelta)
	}
	status := scoreInconclusive
	if delta < -0.01 {
		status = scoreMissed
	} else if worst.Lower >= -0.01 {
		status = scoreObserved
	}
	return ScorecardCheck{Key: "accuracy", Title: "Accuracy vs reference", Status: status, Value: fmt.Sprintf("%+.2f pp overall", 100*c.Overall.AccuracyDelta),
		Target: "Lower bound ≥ −1 pp",
		Detail: fmt.Sprintf("The weakest adjusted lower bound is %+.2f pp for %s. The screen uses whole groups and covers every workload and baseline. Development data cannot establish preservation.", 100*worst.Lower, worst.Family),
		Next:   "Freeze your policy and quality floors. Collect independent examples for each critical workload."}
}

func (r *ScorecardReport) savings(index int) ScorecardCheck {
	checks := []ScorecardCheck{
		{Key: "reference_cost", Title: "Savings vs reference", Target: "At least 20%"},
		{Key: "fixed_cost", Title: "Savings vs cheapest fixed", Target: "Above 0%"},
		{Key: "competitor_cost", Title: "Savings vs another router", Target: "At least 10%"},
	}
	out := checks[index]
	out.Status = scoreMissing
	out.Next = "Confirm positive savings and preserved quality on an independent holdout."
	if index >= len(r.Comparisons) {
		out.Value = "No worksheet"
		out.Detail = "Use the same graded tasks and pool to compare another router."
		out.Next = "Attach a completed Head to head worksheet including routing overhead."
		return out
	}
	c := r.Comparisons[index]
	m := c.Overall
	switch {
	case m.Candidate.Successful == 0 || m.Baseline.Successful == 0:
		out.Value = "No valid ratio"
		out.Status = scoreMissed
		out.Detail = "At least one strategy delivered zero correct, on-time completions."
		out.Next = "Resolve the failures before comparing costs."
	case m.Savings == nil:
		out.Value = "Unavailable"
		out.Detail = "A cost is missing or the baseline cost per success is zero."
		out.Next = "Check token prices, local costs and usage for both strategies."
	default:
		s := *m.Savings
		out.Status = resultStatus([]bool{s >= .20-1e-12, s > 0, s >= .10-1e-12}[index])
		out.Value = fmt.Sprintf("%.1f%% saved", 100*s)
		if s < 0 {
			out.Value = fmt.Sprintf("%.1f%% more", -100*s)
		}
		out.Detail = fmt.Sprintf("Cost per success was $%.6g vs $%.6g across %d paired tasks. This is a point estimate including failed attempts and configured overhead.", *m.Candidate.PerSuccessUSD, *m.Baseline.PerSuccessUSD, m.Tasks)
		if index == 1 {
			out.Detail += " Each training split selects the cheapest eligible fixed model."
		}
		if c.Unsupported > 0 {
			out.Status = scoreInconclusive
			out.Detail += fmt.Sprintf(" %d unsupported tasks were excluded from both sides.", c.Unsupported)
			out.Next = "Review the coverage gap before comparing the entire workload."
		}
	}
	return out
}

func (r *ScorecardReport) equalBudget() ScorecardCheck {
	c := ScorecardCheck{Key: "equal_budget", Title: "Accuracy at equal spend", Target: "At least +2 pp", Status: scoreMissing,
		Value: "No comparison", Detail: "Compare correct answers with the same spending cap and deadlines. Unfinished tasks stay in the denominator.",
		Next: "Set a shared cap and attach a completed router worksheet."}
	if r.BudgetUSD == nil || len(r.Comparisons) < 3 {
		return c
	}
	comp := r.Comparisons[2]
	b := comp.Budget
	if b == nil {
		c.Detail = "An unknown charge prevents a fair budget comparison."
		c.Next = "Supply prices and measured overhead for both paths."
		return c
	}
	n := comp.Overall.Tasks
	delta := b.Candidate.Correct - b.Baseline.Correct
	c.Value = fmt.Sprintf("%+.2f pp", 100*float64(delta)/float64(n))
	c.Status = resultStatus(delta*100 >= 2*n && b.Candidate.Successful > 0)
	c.Detail = fmt.Sprintf("%d vs %d correct on %d paired tasks. %d vs %d also met both deadlines. Each side could spend $%.6g.", b.Candidate.Correct, b.Baseline.Correct, n, b.Candidate.Successful, b.Baseline.Successful, b.LimitUSD)
	c.Next = "Test the strongest eligible competitor and confirm a positive adjusted lower bound on fresh tasks."
	if comp.Unsupported > 0 {
		c.Status = scoreInconclusive
		c.Detail += fmt.Sprintf(" %d tasks were unsupported.", comp.Unsupported)
	}
	return c
}

func (r *ScorecardReport) speed() ScorecardCheck {
	c := ScorecardCheck{Key: "latency", Title: "Gateway overhead", Target: "p95 increase ≤ 5 ms", Status: scoreMissing,
		Value: "Not measured", Detail: "Compare direct and gateway streams against the same loopback fixture. This test is independent of model quality.",
		Next: "Run the standard 4 KiB speed test at 100 requests per second."}
	l := r.Latency
	if l == nil {
		return c
	}
	if !l.Valid || l.DeltaP95MS == nil {
		c.Value = "Invalid run"
		c.Status = scoreMissed
		c.Detail = "A warmup, stream, or request count failed. The p95 difference is withheld."
		c.Next = "Inspect errors and attempts, then repeat on an idle machine."
		return c
	}
	c.Status = resultStatus(*l.DeltaP95MS <= 5)
	c.Value = fmt.Sprintf("%+.3f ms", *l.DeltaP95MS)
	c.Detail = fmt.Sprintf("Gateway p95 %.3f ms minus direct p95 %.3f ms to first useful output. The stretch target is 1.5 ms.", l.Gateway.First.P95, l.Direct.First.P95)
	if l.Preset != "standard" {
		c.Status = scoreInconclusive
		c.Value += " · diagnostic"
		c.Detail += " This preset is diagnostic. Only the standard run is scored."
	} else {
		c.Next = "Repeat under comparable load and check dispatch lag before generalizing this result."
	}
	return c
}

func (r *ScorecardReport) tasks() ScorecardCheck {
	c := ScorecardCheck{Key: "whole", Title: "Whole tasks", Status: scoreMissing, Target: "No fewer successes", Value: "No report",
		Detail: "Assess final state and complete tool workflows separately from replay.",
		Next:   "Run Whole tasks and attach its JSON report."}
	e := r.Whole
	if e == nil {
		return c
	}
	c.Value = fmt.Sprintf("%d vs %d of %d", e.Candidate.Successful, e.Baseline.Successful, e.Candidate.Tasks)
	c.Status = resultStatus(e.Candidate.Successful >= e.Baseline.Successful && e.Candidate.Successful > 0)
	c.Detail = fmt.Sprintf("Correct and on time across the entire task. The two paths made %d and %d calls. This report is separate from the routing matrix.", e.Candidate.Calls, e.Baseline.Calls)
	c.Next = "Review failures and repeat with matched, independent tasks."
	if e.Simulated {
		c.Detail = "Simulated providers. " + c.Detail
	}
	if e.Stopped != "" {
		c.Status = scoreMissed
		c.Detail = "The run stopped early. Unfinished tasks count as failures. " + c.Detail
	}
	return c
}

func (r *ScorecardReport) safety() ScorecardCheck {
	c := ScorecardCheck{Key: "safety", Title: "Safety checks", Status: scoreMissing, Target: "Zero violations", Value: "Unverified",
		Detail: "No full safety audit is attached. An empty incident list cannot establish safety.",
		Next:   "Check data boundaries, tool effects, request fidelity and hard spending limits."}
	var issues []string
	for _, code := range r.Incidents {
		issues = append(issues, incidentNames[code])
	}
	if e := r.Whole; e != nil && e.Checks > 0 {
		c.Value = fmt.Sprintf("%d/%d recovery checks", e.Passed, e.Checks)
		c.Detail = "Recovery checks cover simulated tool failures only. Other safety checks remain unverified."
		if e.Passed != e.Checks {
			issues = append(issues, "failed tool recovery check")
		}
	}
	if e := r.Study; e != nil && e.IncorrectRestores > 0 {
		issues = append(issues, "incorrect LLMR restore")
	}
	if len(issues) > 0 {
		c.Status = scoreBlocked
		c.Value = fmt.Sprintf("%d blocking issues", len(issues))
		if len(issues) == 1 {
			c.Value = "1 blocking issue"
		}
		c.Detail = "Review the recorded evidence for " + strings.Join(issues, ", ") + "."
		c.Next = "Resolve each issue and verify the fix before changing traffic."
	}
	return c
}
