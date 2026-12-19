package gateway

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"llmr.local/eval/whole"
	"llmr.local/internal/strictjson"
	"llmr.local/internal/study"
	"llmr.local/pkg/lab"
)

const scorecardSchema = "llmr.scorecard.v1"

var incidentNames = map[string]string{
	"egress": "unauthorized transfer", "leak": "cross-project disclosure", "duplicate": "duplicate tool effect",
	"contract": "lost request requirement", "cap": "hard spending limit breached",
}

func (g *Gateway) scorecard(w http.ResponseWriter, r *http.Request) {
	var in ScorecardInput
	// Allow for the escaping of the three embedded JSON files. Each also has
	// a separate decoded size limit. Do not accept summaries in place of data.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 6<<20))
	if err != nil || strictjson.Decode(body, &in) != nil || in.Scenario.ID == "" {
		problem(w, 400, "invalid_scorecard", "Choose a source and check the scorecard fields and evidence sizes.")
		return
	}
	if !g.lab.replay.TryLock() {
		problem(w, 429, "busy", "Another Lab test is running. Try again in a moment.")
		return
	}
	defer g.lab.replay.Unlock()
	src, cases, ok := g.labMatrix(w, in.Scenario.ID)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	report, err := buildScorecard(ctx, src, cases, in)
	if err != nil {
		if ctx.Err() != nil {
			problem(w, 503, "interrupted", "The analysis was interrupted. Try a smaller experiment.")
			return
		}
		problem(w, 400, "invalid_evidence", err.Error())
		return
	}
	// Run the optional, more expensive experiment only after all other
	// inputs have been verified. It cannot see the user's gateway or files.
	if in.Preset != "" {
		stats, err := measureLatency(ctx, in.Preset)
		if err != nil {
			problem(w, 503, "measurement_failed", "The speed test could not finish. Check loopback access and temporary storage, then try again.")
			return
		}
		report.Latency = &stats
	}
	report.assess()
	respond(w, report)
}

func buildScorecard(ctx context.Context, src lab.Source, data []lab.Case, in ScorecardInput) (ScorecardReport, error) {
	var out ScorecardReport
	if in.Candidate == "" {
		in.Candidate = "rules"
	}
	if in.Candidate != "rules" && in.Candidate != "learned" {
		return out, errors.New("Choose workload rules or learned selection.")
	}
	if _, ok := latencyPresets[in.Preset]; in.Preset != "" && !ok {
		return out, errors.New("Choose a listed latency test.")
	}
	out = ScorecardReport{Schema: scorecardSchema, Candidate: in.Candidate, BudgetUSD: in.BudgetUSD, Incidents: []string{}}
	for _, code := range in.Incidents {
		if incidentNames[code] == "" || slices.Contains(out.Incidents, code) {
			return out, errors.New("Choose distinct incident types from the list.")
		}
		out.Incidents = append(out.Incidents, code)
	}
	if in.WholeJSON != "" {
		var raw whole.Report
		if len(in.WholeJSON) > 512<<10 || strictjson.Decode([]byte(strings.TrimPrefix(in.WholeJSON, "\uFEFF")), &raw) != nil {
			return out, errors.New("Choose a Whole tasks JSON report up to 512 KiB.")
		}
		rep, err := whole.Review(raw)
		if err != nil {
			return out, err
		}
		out.Whole = &ScorecardWhole{Simulated: rep.Simulated, Candidate: rep.Candidate, Baseline: rep.Baseline, Stopped: rep.Stopped, Checks: len(rep.Checks)}
		for _, check := range rep.Checks {
			if check.Passed {
				out.Whole.Passed++
			}
		}
	}
	if in.StudyJSON != "" {
		sheet, err := study.Parse([]byte(in.StudyJSON))
		if err != nil {
			return out, errors.New("Use a moderated study worksheet up to 1 MiB. Check assignments, observations and timestamps. Practice receipts are separate.")
		}
		summary := study.Summarize(sheet)
		out.Study = &ScorecardStudy{Assigned: summary.Participants * 2, Recorded: summary.RecordedVisits}
		for _, group := range summary.Groups {
			if group.Tool != "LLMR" {
				continue
			}
			out.Study.IncorrectRestores += group.IncorrectRestore
			if group.Role == "first_time" {
				out.Study.First = append(out.Study.First, group)
			}
		}
		for _, c := range summary.Comparisons {
			if c.Role == "first_time" {
				out.Study.Comparisons = append(out.Study.Comparisons, c)
			}
		}
	}
	baselines := []string{"reference", "fixed"}
	if in.RouterJSON != "" {
		baselines = append(baselines, "import")
	}
	for _, key := range baselines {
		request := lab.MatchRequest{Scenario: in.Scenario, Candidate: in.Candidate, Baseline: key, BudgetUSD: in.BudgetUSD}
		if key == "import" {
			request.FileJSON = in.RouterJSON
		}
		m, err := lab.Match(ctx, src, request, data)
		if err != nil {
			return out, err
		}
		if key == "reference" {
			out.Source, out.Scenario, out.MatrixID, out.Assigned, out.CandidateLabel = m.Source, m.Scenario, m.MatrixID, m.Assigned, m.CandidateLabel
			// The matrix fingerprint identifies the frozen input. User model
			// nicknames and task-level rows are unnecessary in a shareable report.
			out.Source.Models = slices.Clone(out.Source.Models)
			for i := range out.Source.Models {
				out.Source.Models[i].Label = ""
			}
		} else if m.MatrixID != out.MatrixID || m.Assigned != out.Assigned {
			return out, errors.New("The comparison changed. Select the same source and try again.")
		}
		c := ScorecardComparison{Key: key, Label: m.BaselineLabel, Overall: m.Overall, Families: m.Families, Budget: m.Budget, Unsupported: len(m.Unsupported), Failed: m.Failed}
		// Protect the entire planned family of looks, including workloads a
		// competitor cannot cover. Never make the bound easier by dropping rows.
		looks := len(baselines) * (1 + len(m.Families))
		if key != "reference" {
			looks = len(baselines) * (1 + len(out.Comparisons[0].Families))
		}
		c.Bounds = accuracyScreen(m, looks)
		out.Comparisons = append(out.Comparisons, c)
	}
	return out, nil
}

// A conservative lower screen for paired, fixed choices under independent
// groups. Give each group its original task weight. The mean difference for
// one group lies in [-1,1], so the weighted Hoeffding penalty is
// sqrt(2 * sum(weight²) * log(looks / .05)). Use a Bonferroni split across
// comparisons and families. Development fit and post-selection prevent
// interpreting this diagnostic as a confirmatory test or promotion rule.
func accuracyScreen(m lab.MatchReport, looks int) []ScorecardBound {
	var bounds []ScorecardBound
	for _, metric := range append([]lab.MatchMetrics{m.Overall}, m.Families...) {
		sizes := map[string]int{}
		for _, row := range m.Rows {
			if metric.Family == "all" || metric.Family == row.Family {
				sizes[row.Group]++
			}
		}
		var sum int64
		for _, n := range sizes {
			sum += int64(n) * int64(n)
		}
		penalty := math.Sqrt(2*float64(sum)*math.Log(float64(looks)/.05)) / float64(metric.Tasks)
		bounds = append(bounds, ScorecardBound{Family: metric.Family, Lower: max(-1, metric.AccuracyDelta-penalty)})
	}
	return bounds
}
