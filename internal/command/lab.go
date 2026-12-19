package command

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"strings"
	"text/tabwriter"
	"time"

	"llmr.local/pkg/lab"
)

const labHelp = `LLMR  ·  Routing Lab

  llmr lab sources                         List saved replay sources
  llmr lab replay                          Explore the simulated example
  llmr lab replay -id RUN -family invoice  Replay a saved development run
  llmr lab match                           Compare Rules against Reference
  llmr lab match -candidate learned -baseline fixed
  llmr lab template                        Export a blank routing worksheet
  llmr lab match -file match.json          Compare against imported choices
  llmr lab tasks                           Run the offline whole-task benchmark
  llmr lab tasks -h                        Whole-task benchmark and live preview options
  llmr lab scorecard                       Summarize routing evidence and outstanding checks
  llmr lab scorecard -latency quick         Include a local latency benchmark

Scenario options for replay, match, template and scorecard
  -id ID                    Source ID (default sample)
  -family FAMILY            Include only the selected workload
  -first-ms N  -total-ms N   Override source deadlines in milliseconds
  -volume N                 Future task volume to share evaluation cost (0 excludes it)
  -router-usd USD            Routing overhead per task
  -router-ms MS              Routing delay per task
  -check-usd USD             Document check cost
  -check-ms MS               Document check delay
  -extra-usd USD             Extra cost per model attempt
  -omit ID,ID                Exclude challengers from the replay pool
  -json                      Export the sanitized report including task decisions

Match options
  -candidate KEY            reference, fixed, rules (default), learned,
                            shuffle or model:ID
  -baseline KEY             Same choices, default reference, or import
  -file PATH                Import a completed UTF-8 routing worksheet
                            (implies baseline import)
  -budget-usd USD           Compare outcomes under an optional shared spending cap

Scorecard options
  -candidate KEY            rules (default) or learned
  -budget-usd USD           Optional shared spending cap
  -router PATH              Completed routing worksheet (up to 1 MiB)
  -tasks PATH               Whole-task report (up to 512 KiB)
  -study PATH               Moderated worksheet (up to 1 MiB)
  -latency PRESET           quick, standard, large, long or burst (opt in)
  -incidents LIST           Comma-separated egress, leak, duplicate, contract, cap
  -out PATH                 Save JSON to a new private file
  -json                     Print the full JSON report

Template always writes JSON. For example, run llmr lab template > match.json
in a UTF-8 shell. In Windows PowerShell use
  llmr lab template | Out-File -Encoding utf8 match.json
Fill in the worksheet's router identity and every task decision, keeping the
original scenario, task IDs and model pool. Set router, version and mode
(default or tuned). Set status routed, failed or unsupported, with a retained
model ID for routed tasks. Provide measured decision_ms, decision_usd and
extra_calls, using zero when none. Unsupported tasks require zero overhead.

Omitting -family includes all workloads. Deadlines default to those of the
source. Use llmr lab -dir PATH <command> to select a gateway state directory.
Replay and match explore saved evidence offline with held-out groups. The
whole-task benchmark makes zero provider calls by default. An explicit live
run with a cost cap makes provider calls. Lab reports cannot qualify or activate
a routing policy.
`

func (c client) lab(args []string, w io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(w, labHelp)
		return nil
	}
	sub := args[0]
	f := flag.NewFlagSet("llmr lab "+sub, flag.ContinueOnError)
	f.SetOutput(w)
	asJSON := f.Bool("json", false, "output JSON")
	var scenario lab.Scenario
	var omit string
	var match matchFlags
	var scorecard scorecardFlags
	switch sub {
	case "sources":
	case "replay", "match", "template", "scorecard":
		labScenarioFlags(f, &scenario, &omit)
		if sub == "match" {
			match.register(f)
		}
		if sub == "scorecard" {
			scorecard.register(f)
		}
	default:
		return errors.New("unknown lab command. Run llmr lab -h")
	}
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments. Run llmr lab -h")
	}
	if sub == "sources" {
		var out struct {
			Sources []lab.Source `json:"sources"`
		}
		if err := c.call("lab", nil, &out); err != nil {
			return err
		}
		if *asJSON {
			return writeComparisonJSON(w, out)
		}
		return printLabSources(w, out.Sources)
	}
	if err := validateLabScenario(&scenario, omit); err != nil {
		return err
	}
	switch sub {
	case "scorecard":
		return c.labScorecard(f, scenario, scorecard, *asJSON, w)
	case "match":
		return c.labMatch(f, scenario, match, *asJSON, w)
	case "template":
		var worksheet lab.MatchFile
		if err := c.call("lab/template", scenario, &worksheet); err != nil {
			return err
		}
		return writeComparisonJSON(w, worksheet)
	}
	var report lab.Report
	if err := c.call("lab/replay", scenario, &report); err != nil {
		return err
	}
	if *asJSON {
		return writeComparisonJSON(w, report)
	}
	return printLabReplay(w, report)
}

func labScenarioFlags(f *flag.FlagSet, scenario *lab.Scenario, omit *string) {
	f.StringVar(&scenario.ID, "id", "sample", "replay source ID from llmr lab sources")
	f.StringVar(&scenario.Family, "family", "", "workload family, empty includes all")
	f.IntVar(&scenario.FirstMS, "first-ms", 0, "first-output deadline in milliseconds, 0 uses source")
	f.IntVar(&scenario.TotalMS, "total-ms", 0, "completion deadline in milliseconds, 0 uses source")
	f.IntVar(&scenario.Volume, "volume", 0, "future task volume, 0 excludes evaluation cost")
	f.Float64Var(&scenario.RouterUSD, "router-usd", 0, "routing cost in USD per task")
	f.Float64Var(&scenario.RouterMS, "router-ms", 0, "routing delay in milliseconds per task")
	f.Float64Var(&scenario.CheckUSD, "check-usd", 0, "document check cost in USD")
	f.Float64Var(&scenario.CheckMS, "check-ms", 0, "document check delay in milliseconds")
	f.Float64Var(&scenario.ExtraUSD, "extra-usd", 0, "extra cost in USD per model attempt")
	f.StringVar(omit, "omit", "", "comma-separated challenger IDs to exclude")
}

func validateLabScenario(scenario *lab.Scenario, omit string) error {
	if strings.TrimSpace(scenario.ID) == "" {
		return errors.New("provide -id from llmr lab sources")
	}
	if scenario.FirstMS < 0 || scenario.FirstMS > 120000 || scenario.TotalMS < 0 || scenario.TotalMS > 120000 ||
		(scenario.FirstMS > 0 && scenario.TotalMS > 0 && scenario.FirstMS > scenario.TotalMS) {
		return errors.New("use deadlines from 0 to 120000 ms, with first-output at or before completion")
	}
	if scenario.Volume < 0 {
		return errors.New("-volume must be nonnegative")
	}
	for _, value := range []float64{scenario.RouterUSD, scenario.RouterMS, scenario.CheckUSD, scenario.CheckMS, scenario.ExtraUSD} {
		if value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return errors.New("routing, check and extra costs and delays must be finite and nonnegative")
		}
	}
	scenario.Omit = []string{}
	if omit != "" {
		for _, id := range strings.Split(omit, ",") {
			id = strings.TrimSpace(id)
			if id == "" {
				return errors.New("-omit requires comma-separated challenger IDs")
			}
			scenario.Omit = append(scenario.Omit, id)
		}
	}
	return nil
}

func printLabSources(w io.Writer, sources []lab.Source) error {
	fmt.Fprintln(w, "Routing Lab sources")
	fmt.Fprintln(w, "Offline replays use saved development evidence and make zero provider calls.")
	fmt.Fprintln(w)
	tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tab, "ID\tSUITE\tTASKS\tCREATED\tWORKLOADS\tSTATUS")
	for _, source := range sources {
		status := "Available"
		if source.Illustrative {
			status = "Simulated"
		}
		if source.Blocked != "" {
			status = source.Blocked
		}
		created := "—"
		if source.CreatedAt != nil {
			created = source.CreatedAt.Local().Format(time.DateOnly)
		}
		fmt.Fprintf(tab, "%s\t%s\t%d\t%s\t%s\t%s\n", source.ID, source.Suite, source.Tasks, created, strings.Join(source.Families, ", "), status)
	}
	if err := tab.Flush(); err != nil {
		return err
	}
	for _, source := range sources {
		var models []string
		for _, model := range source.Models {
			models = append(models, fmt.Sprintf("%s (%s)", model.Label, model.ID))
		}
		if len(models) > 0 {
			fmt.Fprintf(w, "  %s models  %s\n", source.ID, strings.Join(models, ", "))
		}
	}
	fmt.Fprintln(w, "\nUse llmr lab replay -id ID to explore an available source.")
	return nil
}

func labSavings(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return fmt.Sprintf("%+.1f%%", 100*(*v))
}

func labMillis(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return fmt.Sprintf("%.0f", *v)
}

func printLabReplay(w io.Writer, report lab.Report) error {
	fmt.Fprintf(w, "Routing Lab  ·  %s (%s)\n", report.Source.ID, report.Source.Suite)
	if report.Source.Illustrative {
		fmt.Fprintln(w, "Simulated example.")
	}
	scenario := report.Scenario
	family := scenario.Family
	if family == "" {
		family = "All workloads"
	}
	fmt.Fprintf(w, "%s  ·  %d tasks  ·  %d held-out groups  ·  %d folds\n", family, report.Tasks, report.Groups, report.Folds)
	fmt.Fprintf(w, "Deadlines  %d ms first output / %d ms completion\n", scenario.FirstMS, scenario.TotalMS)
	fmt.Fprintf(w, "Assumed routing cost $%g and delay %g ms per task. Check cost $%g and delay %g ms. Extra cost $%g per attempt.\n",
		scenario.RouterUSD, scenario.RouterMS, scenario.CheckUSD, scenario.CheckMS, scenario.ExtraUSD)
	if len(scenario.Omit) > 0 {
		fmt.Fprintf(w, "Excluded challengers  %s\n", strings.Join(scenario.Omit, ", "))
	}
	fmt.Fprintf(w, "Evaluation cost  %s", money(report.EvaluationUSD))
	if scenario.Volume > 0 {
		fmt.Fprintf(w, " spread across %d future tasks\n", scenario.Volume)
	} else {
		fmt.Fprintln(w, " (excluded from replay costs)")
	}
	fmt.Fprintf(w, "Hindsight ceiling  %d/%d tasks could succeed. Avoidable cost on reference successes  %s.\n", report.PossibleSuccesses, report.Tasks, money(report.AvoidableUSD))
	fmt.Fprintln(w, "\nSuccess requires correctness and both deadlines. Savings compare cost per success with the reference.")
	tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tab, "POLICY\tSUCCESS\tCORRECT\tON TIME\tCOST/SUCCESS\tSAVINGS\t95% GROUPED INTERVAL\tP95 FIRST/TOTAL MS")
	for _, policy := range report.Policies {
		interval := "unknown"
		if policy.Low != nil && policy.High != nil {
			interval = labSavings(policy.Low) + " to " + labSavings(policy.High)
		}
		fmt.Fprintf(tab, "%s\t%d/%d\t%d/%d\t%d/%d\t%s\t%s\t%s\t%s / %s\n",
			policy.Label, policy.Successful, policy.Tasks, policy.Correct, policy.Tasks, policy.OnTime, policy.Tasks,
			money(policy.PerSuccessUSD), labSavings(policy.Savings), interval, labMillis(policy.P95FirstMS), labMillis(policy.P95TotalMS))
	}
	if err := tab.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w, "\nDecision diagnostics")
	tab = tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tab, "POLICY\tCHANGED\tABSTENTIONS\tATTEMPTS\tCHECKS\tESCALATIONS\tFALSE ACCEPTS")
	for _, policy := range report.Policies {
		fmt.Fprintf(tab, "%s\t%d\t%d\t%d\t%d\t%d\t%d\n",
			policy.Label, policy.Changed, policy.Abstentions, policy.Attempts, policy.Checks, policy.Escalations, policy.FalseAccepts)
	}
	if err := tab.Flush(); err != nil {
		return err
	}
	if report.Calibration.Brier != nil {
		fmt.Fprintf(w, "\nCalibration  %d held-out predictions, Brier %.4f, %d confident errors.\n",
			report.Calibration.Predictions, *report.Calibration.Brier, report.Calibration.ConfidentErrors)
	}
	if report.Advice != "" {
		fmt.Fprintf(w, "\n%s\n", report.Advice)
	}
	fmt.Fprintln(w, "\nIntervals reflect grouped sampling uncertainty. Unknown charges or limited evidence can leave costs and savings unresolved.")
	fmt.Fprintln(w, "Exploratory offline replay. The ceiling is hindsight, and checks and escalations are simulated. Zero provider calls or traffic changes.")
	fmt.Fprintln(w, "Use -json for the full scenario, calibration bins and individual task decisions.")
	return nil
}
