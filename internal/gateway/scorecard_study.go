package gateway

import (
	"fmt"
	"strings"
)

func (r *ScorecardReport) onboarding() ScorecardCheck {
	c := ScorecardCheck{Key: "setup", Title: "First connection", Target: "Median < 2 min · ≥90% unaided", Status: scoreMissing,
		Value: "No observations", Detail: "First-time users must connect and explain the route unaided within five minutes. Windows and headless visits are checked separately.",
		Next: "Attach a completed moderated study worksheet. Exclude practice runs."}
	e := r.Study
	if e == nil || e.Recorded == 0 {
		return c
	}
	complete, meets := len(e.First) == 2, true
	var parts []string
	for _, g := range e.First {
		if g.FirstConnectMedianSeconds == nil || g.FirstConnectMedianN != g.Assigned || g.MissingFields["status"] != 0 || g.MissingFields["assistance_task"] != 0 || g.MissingFields["explain_destination_seconds"] != 0 {
			complete = false
		}
		label := "unobserved"
		if g.FirstConnectMedianSeconds != nil {
			label = fmt.Sprintf("%.1f s", *g.FirstConnectMedianSeconds)
			if *g.FirstConnectMedianSeconds >= 120 {
				meets = false
			}
		}
		if g.UnaidedFiveMinute*10 < 9*g.Assigned {
			meets = false
		}
		parts = append(parts, fmt.Sprintf("%s %s median, %d/%d unaided", g.Surface, label, g.UnaidedFiveMinute, g.Assigned))
	}
	if complete {
		c.Status = resultStatus(meets)
	} else {
		c.Status = scoreInconclusive
	}
	c.Value = fmt.Sprintf("%d/%d visits recorded", e.Recorded, e.Assigned)
	c.Detail = strings.Join(parts, ". ") + ". The five-minute rate includes every assigned first visit for LLMR."
	c.Next = "Check timing coverage and assistance on each surface. Include both Windows and headless users."
	return c
}

func (r *ScorecardReport) usability() ScorecardCheck {
	c := ScorecardCheck{Key: "usability", Title: "Setup through undo", Target: "At least 25% faster", Status: scoreMissing,
		Value: "No comparison", Detail: "Compare the full exercise time for first-time users, with no loss of completion and zero incorrect restores.",
		Next: "Collect matched, unassisted visits with a verified restore on both tools."}
	e := r.Study
	if e == nil || e.Recorded == 0 {
		return c
	}
	if e.IncorrectRestores > 0 {
		c.Value = fmt.Sprintf("Incorrect restores · %d", e.IncorrectRestores)
		c.Status = scoreMissed
		c.Detail = "At least one LLMR visit ended with an incorrect restore or needed a correction."
		return c
	}
	complete, meets := len(e.Comparisons) == 2, true
	var results []string
	for _, m := range e.Comparisons {
		if m.MedianSavingPercent == nil {
			complete = false
			continue
		}
		if *m.MedianSavingPercent < 25 {
			meets = false
		}
		results = append(results, fmt.Sprintf("%s %+.1f%%", m.Surface, *m.MedianSavingPercent))
	}
	if len(results) > 0 {
		c.Value = strings.Join(results, " · ")
		c.Detail = "Median time savings against the study comparator. The worksheet and routing matrix are independent. Both surfaces need complete, error-free evidence."
	}
	if complete {
		c.Status = resultStatus(meets)
	}
	return c
}
