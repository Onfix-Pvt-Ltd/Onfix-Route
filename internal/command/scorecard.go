package command

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"unicode/utf8"

	"llmr.local/internal/gateway"
	"llmr.local/pkg/lab"
)

type scorecardFlags struct {
	candidate, router, tasks, study, latency, incidents, out string
	budgetUSD                                                float64
}

func (s *scorecardFlags) register(f *flag.FlagSet) {
	f.StringVar(&s.candidate, "candidate", "rules", "rules or learned")
	f.Float64Var(&s.budgetUSD, "budget-usd", 0, "optional shared spending cap in USD")
	f.StringVar(&s.router, "router", "", "completed routing worksheet")
	f.StringVar(&s.tasks, "tasks", "", "whole-task JSON report")
	f.StringVar(&s.study, "study", "", "moderated worksheet")
	f.StringVar(&s.latency, "latency", "", "optional local benchmark preset, quick, standard, large, long or burst")
	f.StringVar(&s.incidents, "incidents", "", "comma-separated egress, leak, duplicate, contract, cap")
	f.StringVar(&s.out, "out", "", "save JSON to a new private file")
}

func (c client) labScorecard(f *flag.FlagSet, scenario lab.Scenario, s scorecardFlags, asJSON bool, w io.Writer) error {
	visited := map[string]bool{}
	f.Visit(func(option *flag.Flag) { visited[option.Name] = true })
	if s.candidate != "rules" && s.candidate != "learned" {
		return errors.New("-candidate requires rules or learned")
	}
	req := gateway.ScorecardInput{Scenario: scenario, Candidate: s.candidate, Preset: s.latency}
	if visited["budget-usd"] {
		if s.budgetUSD < 0 || s.budgetUSD > 1e9 || math.IsNaN(s.budgetUSD) || math.IsInf(s.budgetUSD, 0) {
			return errors.New("-budget-usd requires a finite value from 0 to 1000000000")
		}
		req.BudgetUSD = &s.budgetUSD
	}
	if visited["latency"] {
		switch s.latency {
		case "quick", "standard", "large", "long", "burst":
		default:
			return errors.New("-latency requires quick, standard, large, long or burst")
		}
	}
	if visited["incidents"] {
		seen := map[string]bool{}
		for _, incident := range strings.Split(s.incidents, ",") {
			incident = strings.TrimSpace(incident)
			switch incident {
			case "egress", "leak", "duplicate", "contract", "cap":
			default:
				return errors.New("-incidents requires comma-separated egress, leak, duplicate, contract or cap")
			}
			if seen[incident] {
				return errors.New("-incidents requires distinct incident codes")
			}
			seen[incident] = true
			req.Incidents = append(req.Incidents, incident)
		}
	}
	for _, source := range []struct {
		flag, path string
		maxBytes   int64
		dst        *string
	}{
		{"router", s.router, lab.MaxMatchFile, &req.RouterJSON},
		{"tasks", s.tasks, 512 << 10, &req.WholeJSON},
		{"study", s.study, 1 << 20, &req.StudyJSON},
	} {
		if visited[source.flag] {
			raw, err := readScorecardEvidence(source.flag, source.path, source.maxBytes)
			if err != nil {
				return err
			}
			*source.dst = raw
		}
	}
	var file *os.File
	if visited["out"] {
		if strings.TrimSpace(s.out) == "" {
			return errors.New("-out requires a file path")
		}
		var err error
		file, err = os.OpenFile(s.out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return fmt.Errorf("could not create new report file: %w", err)
		}
		info, statErr := file.Stat()
		defer func() {
			file.Close()
			// Remove only the original empty reservation on failure.
			current, err := os.Lstat(s.out)
			if err == nil && current.Size() == 0 && info != nil && os.SameFile(info, current) {
				os.Remove(s.out)
			}
		}()
		if statErr != nil || !info.Mode().IsRegular() {
			return errors.New("-out requires a new regular file")
		}
	}
	var report gateway.ScorecardReport
	if err := c.call("lab/scorecard", req, &report); err != nil {
		return err
	}
	if report.Schema != "llmr.scorecard.v1" {
		return errors.New("unexpected scorecard report schema")
	}
	if file != nil {
		if err := errors.Join(writeComparisonJSON(file, report), file.Close()); err != nil {
			return err
		}
	}
	if asJSON {
		return writeComparisonJSON(w, report)
	}
	if err := printLabScorecard(w, report); err != nil {
		return err
	}
	if file != nil {
		_, err := fmt.Fprintln(w, "\nReport saved to", s.out)
		return err
	}
	return nil
}

func readScorecardEvidence(name, path string, limit int64) (string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("provide a readable regular JSON file with -%s", name)
	}
	if info.Size() > limit {
		return "", fmt.Errorf("-%s file exceeds %d KiB", name, limit>>10)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("could not open -%s file", name)
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("provide a readable regular JSON file with -%s", name)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return "", fmt.Errorf("could not read -%s file", name)
	}
	if int64(len(data)) > limit {
		return "", fmt.Errorf("-%s file exceeds %d KiB", name, limit>>10)
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 {
		return "", fmt.Errorf("provide nonempty UTF-8 JSON with -%s", name)
	}
	return string(data), nil
}

func printLabScorecard(w io.Writer, r gateway.ScorecardReport) error {
	fmt.Fprintf(w, "Routing Lab scorecard  ·  %s (%s)\n", r.Source.ID, r.Source.Suite)
	if r.Source.Illustrative {
		fmt.Fprintln(w, "Simulated example.")
	}
	fmt.Fprintf(w, "%s  ·  %d assigned tasks\nVerdict  %s\n%s\n", r.CandidateLabel, r.Assigned, r.Verdict, r.Summary)
	if r.BudgetUSD != nil {
		fmt.Fprintf(w, "Shared spending cap  %s per arm\n", money(r.BudgetUSD))
	}
	if len(r.Incidents) > 0 {
		fmt.Fprintf(w, "Reported incidents  %s\n", strings.Join(r.Incidents, ", "))
	}
	for _, check := range r.Checks {
		fmt.Fprintf(w, "\n[%s] %s\n  Observed  %s\n  Target    %s\n", check.Status, check.Title, check.Value, check.Target)
		if check.Detail != "" {
			fmt.Fprintln(w, " ", check.Detail)
		}
		if check.Next != "" {
			fmt.Fprintln(w, "  Next step ", check.Next)
		}
	}
	for _, comp := range r.Comparisons {
		m := comp.Overall
		fmt.Fprintf(w, "\nAgainst %s  ·  %d paired tasks, %d groups, %d unsupported\n", comp.Label, m.Tasks, m.Groups, comp.Unsupported)
		fmt.Fprintf(w, "  Successful (candidate / baseline)  %d / %d\n  Cost per success  %s / %s\n", m.Candidate.Successful, m.Baseline.Successful, money(m.Candidate.PerSuccessUSD), money(m.Baseline.PerSuccessUSD))
		fmt.Fprintf(w, "  Accuracy difference %s, cost savings %s\n", matchAccuracy(m.AccuracyDelta), labSavings(m.Savings))
		if b := comp.Budget; b != nil {
			fmt.Fprintf(w, "  Under cap successful %d / %d, spent %s / %s\n", b.Candidate.Successful, b.Baseline.Successful, money(&b.Candidate.SpentUSD), money(&b.Baseline.SpentUSD))
		}
	}
	if l := r.Latency; l != nil {
		fmt.Fprintf(w, "\nLocal latency benchmark  %s  ·  valid %t\n", l.Preset, l.Valid)
		fmt.Fprintf(w, "%d bytes, %d deployments, %d requests/s, %d requests, clock %s\n", l.Bytes, l.Deployments, l.Rate, l.Count, l.Clock)
		for _, arm := range []struct {
			name string
			p    gateway.LatencyPath
		}{{"Direct", l.Direct}, {"Gateway", l.Gateway}} {
			p := arm.p
			fmt.Fprintf(w, "  %s  %.1f req/s, %d sent, %d errors, %d on time, %d attempts, cold %.1f ms\n", arm.name, p.RPS, p.Sent, p.Errors, p.OnTime, p.Attempts, p.ColdMS)
			fmt.Fprintf(w, "    First / total / dispatch lag p95  %.1f / %.1f / %.1f ms, CPU %.3f s, allocated %d bytes\n", p.First.P95, p.Total.P95, p.Lag.P95, p.CPUSeconds, p.AllocBytes)
		}
		fmt.Fprintf(w, "  Gateway added p95  %s ms\n", labMillis(l.DeltaP95MS))
	}
	_, err := fmt.Fprintln(w, "\nExploratory evidence only. Qualification and policy activation require independent review. Use -json for the complete report.")
	return err
}
