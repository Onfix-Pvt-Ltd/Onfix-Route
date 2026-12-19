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
	"text/tabwriter"
	"unicode/utf8"

	"llmr.local/pkg/lab"
)

type matchFlags struct {
	candidate string
	baseline  string
	file      string
	budgetUSD float64
}

func (m *matchFlags) register(f *flag.FlagSet) {
	f.StringVar(&m.candidate, "candidate", "rules", "reference, fixed, rules, learned, shuffle or model:ID")
	f.StringVar(&m.baseline, "baseline", "reference", "same keys as candidate, or import with -file")
	f.StringVar(&m.file, "file", "", "completed UTF-8 routing worksheet, implies import baseline")
	f.Float64Var(&m.budgetUSD, "budget-usd", 0, "optional spending cap in USD applied to both arms")
}

func validMatchPolicy(key string) bool {
	switch key {
	case "reference", "fixed", "rules", "learned", "shuffle":
		return true
	}
	id, ok := strings.CutPrefix(key, "model:")
	return ok && id != "" && strings.TrimSpace(id) == id
}

func (c client) labMatch(f *flag.FlagSet, scenario lab.Scenario, m matchFlags, asJSON bool, w io.Writer) error {
	if !validMatchPolicy(m.candidate) {
		return errors.New("choose a built-in -candidate or model:ID. See llmr lab -h")
	}
	// A visited flag distinguishes an omitted cap from an explicitly zero cap
	// and an implicit import baseline from a conflicting explicit choice.
	visited := map[string]bool{}
	f.Visit(func(fl *flag.Flag) { visited[fl.Name] = true })
	if visited["file"] {
		if strings.TrimSpace(m.file) == "" || visited["baseline"] && m.baseline != "import" {
			return errors.New("-file requires a worksheet path and implies -baseline import")
		}
		m.baseline = "import"
	} else if m.baseline == "import" {
		return errors.New("-baseline import requires -file. Use llmr lab template to create a worksheet")
	} else if !validMatchPolicy(m.baseline) {
		return errors.New("choose a built-in -baseline or model:ID. See llmr lab -h")
	}
	if m.candidate == m.baseline {
		return errors.New("choose different policies for -candidate and -baseline")
	}
	req := lab.MatchRequest{Scenario: scenario, Candidate: m.candidate, Baseline: m.baseline}
	if visited["budget-usd"] {
		if m.budgetUSD < 0 || m.budgetUSD > 1e9 || math.IsNaN(m.budgetUSD) || math.IsInf(m.budgetUSD, 0) {
			return errors.New("-budget-usd requires a finite value from 0 to 1000000000")
		}
		req.BudgetUSD = &m.budgetUSD
	}
	if visited["file"] {
		fileJSON, err := readMatchFile(m.file)
		if err != nil {
			return err
		}
		req.FileJSON = fileJSON
	}
	var report lab.MatchReport
	if err := c.call("lab/match", req, &report); err != nil {
		return err
	}
	if asJSON {
		return writeComparisonJSON(w, report)
	}
	return printLabMatch(w, report)
}

func readMatchFile(path string) (string, error) {
	const maxBytes = lab.MaxMatchFile
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("provide a readable regular worksheet file with -file")
	}
	if info.Size() > maxBytes {
		return "", errors.New("worksheet file exceeds 1 MiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", errors.New("could not open worksheet file")
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("provide a readable regular worksheet file with -file")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return "", errors.New("could not read worksheet file")
	}
	if len(data) > maxBytes {
		return "", errors.New("worksheet file exceeds 1 MiB")
	}
	// Windows PowerShell's UTF-8 output starts with a BOM. Preserve the
	// remaining text verbatim so server validation sees every original key.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(data) {
		return "", errors.New("save the worksheet as UTF-8 JSON")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", errors.New("worksheet file is empty. Use llmr lab template to create a worksheet")
	}
	return string(data), nil
}

func matchAccuracy(v float64) string {
	return fmt.Sprintf("%+.1f pp", 100*v)
}

func matchRange(low, high *float64, format func(float64) string) string {
	if low == nil || high == nil {
		return "unavailable"
	}
	return format(*low) + " to " + format(*high)
}

func printMatchMetrics(w io.Writer, label string, m lab.MatchMetrics) error {
	fmt.Fprintf(w, "\n%s  ·  %d paired tasks  ·  %d held-out groups\n", label, m.Tasks, m.Groups)
	tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tab, "METRIC\tCANDIDATE\tBASELINE")
	c, b := m.Candidate, m.Baseline
	fmt.Fprintf(tab, "Successful\t%d/%d\t%d/%d\n", c.Successful, m.Tasks, b.Successful, m.Tasks)
	fmt.Fprintf(tab, "Correct\t%d/%d\t%d/%d\n", c.Correct, m.Tasks, b.Correct, m.Tasks)
	fmt.Fprintf(tab, "On time\t%d/%d\t%d/%d\n", c.OnTime, m.Tasks, b.OnTime, m.Tasks)
	fmt.Fprintf(tab, "Total cost\t%s\t%s\n", money(c.TotalUSD), money(b.TotalUSD))
	fmt.Fprintf(tab, "Cost per success\t%s\t%s\n", money(c.PerSuccessUSD), money(b.PerSuccessUSD))
	fmt.Fprintf(tab, "P95 first / total (ms)\t%s / %s\t%s / %s\n", labMillis(c.P95FirstMS), labMillis(c.P95TotalMS), labMillis(b.P95FirstMS), labMillis(b.P95TotalMS))
	fmt.Fprintf(tab, "Model calls\t%d\t%d\nExtra routing calls\t%d\t%d\n", c.ModelCalls, b.ModelCalls, c.ExtraCalls, b.ExtraCalls)
	fmt.Fprintf(tab, "Decision cost (sum)\t%s\t%s\n", money(&c.DecisionUSD), money(&b.DecisionUSD))
	fmt.Fprintf(tab, "Decision delay (sum ms)\t%g\t%g\n", c.DecisionMS, b.DecisionMS)
	if err := tab.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(w, "Both succeed %d | Candidate only %d | Baseline only %d | Neither %d | Changed choices %d\n",
		m.Both, m.CandidateOnly, m.BaselineOnly, m.Neither, m.Changed)
	fmt.Fprintf(w, "Accuracy difference  %s  (95%% grouped range %s)\n",
		matchAccuracy(m.AccuracyDelta), matchRange(m.AccuracyLow, m.AccuracyHigh, matchAccuracy))
	fmt.Fprintf(w, "Cost per success savings  %s  (95%% grouped range %s)\n",
		labSavings(m.Savings), matchRange(m.SavingsLow, m.SavingsHigh, func(v float64) string { return labSavings(&v) }))
	return nil
}

func printLabMatch(w io.Writer, report lab.MatchReport) error {
	fmt.Fprintf(w, "Routing Lab match  ·  %s (%s)\n", report.Source.ID, report.Source.Suite)
	if report.Source.Illustrative {
		fmt.Fprintln(w, "Simulated example.")
	}
	fmt.Fprintf(w, "Candidate  %s\nBaseline   %s\n", report.CandidateLabel, report.BaselineLabel)
	scenario := report.Scenario
	family := scenario.Family
	if family == "" {
		family = "All workloads"
	}
	fmt.Fprintf(w, "%s  ·  %d assigned  ·  %d paired tasks\n", family, report.Assigned, report.Overall.Tasks)
	fmt.Fprintf(w, "Deadlines  %d ms first output / %d ms completion\n", scenario.FirstMS, scenario.TotalMS)
	fmt.Fprintf(w, "Scenario routing cost $%g and delay %g ms per task. Extra cost $%g per model attempt.\n", scenario.RouterUSD, scenario.RouterMS, scenario.ExtraUSD)
	if scenario.Volume > 0 {
		fmt.Fprintf(w, "Evaluation costs shared across %d future tasks.\n", scenario.Volume)
	}
	if len(scenario.Omit) > 0 {
		fmt.Fprintf(w, "Excluded challengers  %s\n", strings.Join(scenario.Omit, ", "))
	}
	fmt.Fprintf(w, "Unsupported tasks excluded from both arms  %d | Imported routing failures included  %d\n", len(report.Unsupported), report.Failed)
	if len(report.Unsupported) > 0 {
		fmt.Fprintf(w, "Unsupported task IDs  %s\n", strings.Join(report.Unsupported, ", "))
	}
	fmt.Fprintln(w, "Success requires correctness and both deadlines. Savings compare candidate and baseline cost per success.")
	if err := printMatchMetrics(w, "Overall", report.Overall); err != nil {
		return err
	}
	for _, m := range report.Families {
		if err := printMatchMetrics(w, m.Family, m); err != nil {
			return err
		}
	}
	if b := report.Budget; b != nil {
		fmt.Fprintf(w, "\nShared spending cap  %s per arm\n", money(&b.LimitUSD))
		fmt.Fprintf(w, "Candidate  %d/%d attempted, %d successful, %s spent\n", b.Candidate.Attempted, report.Overall.Tasks, b.Candidate.Successful, money(&b.Candidate.SpentUSD))
		fmt.Fprintf(w, "Baseline   %d/%d attempted, %d successful, %s spent\n", b.Baseline.Attempted, report.Overall.Tasks, b.Baseline.Successful, money(&b.Baseline.SpentUSD))
		fmt.Fprintln(w, "Both arms replay the same task order until the next task exceeds the cap. Unattempted tasks count as failures.")
	} else if report.BudgetUSD != nil {
		fmt.Fprintf(w, "\nSpending-cap replay (%s per arm) unavailable because costs are unknown.\n", money(report.BudgetUSD))
	}
	if s := report.Shuffle; s != nil {
		fmt.Fprintf(w, "\nShuffled baseline mix  %d/%d successful, %s cost per success\n", s.Successful, report.Overall.Tasks, money(s.PerSuccessUSD))
		fmt.Fprintln(w, "This diagnostic preserves baseline model shares within fold and workload and includes decision overhead.")
	}
	if report.Finding != "" {
		fmt.Fprintf(w, "\n%s\n", report.Finding)
	}
	fmt.Fprintln(w, "\nGrouped 95% ranges are descriptive. Limited independent groups or unknown charges can leave results unavailable. Collect more independent development groups to improve evidence coverage.")
	fmt.Fprintln(w, "Exploratory offline comparison. Zero provider calls or traffic changes. Further independent evidence is required for qualification.")
	fmt.Fprintln(w, "Use -json for the complete paired task results, matrix ID and scenario.")
	return nil
}
