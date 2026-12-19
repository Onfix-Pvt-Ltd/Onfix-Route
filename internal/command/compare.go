package command

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"llmr.local/eval/pilot"
	"llmr.local/internal/gateway"
)

const compareHelp = `LLMR  ·  Test my models

  llmr compare demo                       Run the built-in simulated comparison
  llmr compare preview -ids REF,OTHER -suite screen -cap-usd USD
  llmr compare preview -ids REF,OTHER -suite study -cap-usd USD -cases FILE
  llmr compare preview -ids REF,OTHER -suite holdout -cap-usd USD -cases FILE -independent
  llmr compare run -token TOKEN           Start the exact approved preview
  llmr compare status                     Show recent runs, profile and quota signals
  llmr compare report -id RUN             Show per-workload results
  llmr compare cancel -id RUN             Cancel a running comparison
  llmr compare profile -id RUN -mode shadow|pilot|off
  llmr compare sample -version PROFILE    Send the sample shown by status once
  llmr compare feedback -id DECISION -correct=true|false

Preview accepts screen (28 cases), pilot (300 development cases), study
(1 to 1200 private development invoices with up to three challengers), or
holdout (1 to 1200 fresh private invoices with one challenger).
Study groups identify related vendor/templates and may repeat. Groups and
documents used in study become unavailable for qualification. Reserve fresh
independent groups for holdout.
The reference goes first in -ids. Supply an explicit spend cap, even if the models are free.
Options  -first-ms 2000  -total-ms 15000  -max-tokens 256
Preview contacts only the gateway. Real runs can incur provider charges.
Preview with -json includes the exact prompts, including private documents.
Demo and run wait by default. Add -no-wait to start in the background.
Add -rows to report for individual task results.
Use llmr compare -dir PATH <command> to select a gateway state directory.
`

func (c client) compare(args []string, w io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(w, compareHelp)
		return nil
	}
	sub := args[0]
	f := flag.NewFlagSet("llmr compare "+sub, flag.ContinueOnError)
	f.SetOutput(w)
	asJSON := f.Bool("json", false, "output JSON")
	var req gateway.TestRequest
	var ids, file, token, id, mode, version string
	var capUSD float64
	var noWait, rows, correct bool
	switch sub {
	case "preview":
		f.StringVar(&ids, "ids", "", "comma-separated model connection IDs, reference first")
		f.StringVar(&req.Suite, "suite", "screen", "screen, pilot, study or holdout")
		f.Float64Var(&capUSD, "cap-usd", 0, "explicit total USD spend cap")
		f.IntVar(&req.First, "first-ms", 2000, "deadline for first token in milliseconds")
		f.IntVar(&req.Total, "total-ms", 15000, "deadline for completion in milliseconds")
		f.IntVar(&req.Limit, "max-tokens", 256, "maximum output tokens per task")
		f.StringVar(&file, "cases", "", "private JSON invoice cases file")
		f.BoolVar(&req.Independent, "independent", false, "attest to fresh independent vendor/template groups")
	case "demo", "run":
		f.BoolVar(&noWait, "no-wait", false, "return after starting the comparison")
		if sub == "run" {
			f.StringVar(&token, "token", "", "approved preview token")
		}
	case "report", "cancel", "profile", "feedback":
		f.StringVar(&id, "id", "", "run or decision ID")
		switch sub {
		case "report":
			f.BoolVar(&rows, "rows", false, "show every task result")
		case "profile":
			f.StringVar(&mode, "mode", "", "shadow, pilot or off")
		case "feedback":
			f.BoolVar(&correct, "correct", false, "whether the decision produced a correct answer")
		}
	case "sample":
		f.StringVar(&version, "version", "", "shadow profile version shown by status")
	case "status":
	default:
		return errors.New("unknown comparison command. Run llmr compare -h")
	}
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments. Run llmr compare -h")
	}
	explicit := map[string]bool{}
	f.Visit(func(v *flag.Flag) { explicit[v.Name] = true })
	switch sub {
	case "preview":
		if !explicit["cap-usd"] || math.IsNaN(capUSD) || math.IsInf(capUSD, 0) || capUSD < 0 {
			return errors.New("provide an explicit nonnegative -cap-usd")
		}
		if req.Suite != "screen" && req.Suite != "pilot" && req.Suite != "study" && req.Suite != "holdout" {
			return errors.New("choose -suite screen, pilot, study or holdout")
		}
		for _, v := range strings.Split(ids, ",") {
			req.IDs = append(req.IDs, strings.TrimSpace(v))
		}
		req.Cap = &capUSD
		if req.Suite == "holdout" || req.Suite == "study" {
			if req.Suite == "holdout" && (file == "" || !req.Independent) {
				return errors.New("holdout requires -cases FILE and -independent for fresh independent invoice groups")
			}
			if req.Suite == "study" {
				if explicit["independent"] {
					return errors.New("omit -independent for private development study")
				}
				if file == "" {
					return errors.New("study requires -cases FILE with private invoice cases and vendor/template groups")
				}
				if len(req.IDs) < 2 || len(req.IDs) > 4 {
					return errors.New("study requires a reference and one to three challengers in -ids")
				}
			}
			cases, err := readComparisonCases(file)
			if err != nil {
				return err
			}
			req.Cases = cases
		} else if file != "" || req.Independent {
			return errors.New("private cases require -suite study or holdout. Independence attestation requires holdout")
		}
		var quote gateway.Quote
		if err := c.call("tests/preview", req, &quote); err != nil {
			return err
		}
		if *asJSON {
			return writeComparisonJSON(w, quote)
		}
		return printQuote(w, quote)
	case "demo":
		var quote gateway.Quote
		if err := c.call("tests/preview", gateway.TestRequest{Suite: "demo"}, &quote); err != nil {
			return err
		}
		if !quote.WithinCap || quote.Token == "" {
			return errors.New("simulated comparison preview is unavailable")
		}
		token = quote.Token
		fallthrough
	case "run":
		if token == "" {
			return errors.New("provide the token from llmr compare preview")
		}
		return c.runComparison(w, token, noWait, *asJSON)
	case "sample":
		if version == "" {
			return errors.New("review the destination, sample and estimate with llmr compare status, then supply -version")
		}
		var ack struct {
			OK bool `json:"ok"`
		}
		if err := c.call("tests/sample", map[string]string{"version": version}, &ack); err != nil {
			return err
		}
		if !ack.OK {
			return errors.New("the gateway could not confirm the sample. Inspect Activity")
		}
		if *asJSON {
			return writeComparisonJSON(w, ack)
		}
		fmt.Fprintln(w, "The reference passed the sample. Shadow mode is still active. Review the forecast in Activity.")
		return nil
	case "status":
		var status comparisonStatus
		if err := c.call("tests", nil, &status); err != nil {
			return err
		}
		if *asJSON {
			return writeComparisonJSON(w, status)
		}
		return printComparisonStatus(w, status)
	case "report":
		if id == "" {
			return errors.New("provide -id from llmr compare status")
		}
		var report gateway.Report
		if err := c.call("tests/report?id="+url.QueryEscape(id), nil, &report); err != nil {
			return err
		}
		if *asJSON {
			return writeComparisonJSON(w, report)
		}
		printComparisonRun(w, report.Run)
		if rows {
			tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tab, "TASK\tMODEL\tCORRECT\tON TIME\tCOST\tFIRST MS\tTOTAL MS\tFAILURE")
			for _, row := range report.Rows {
				fmt.Fprintf(tab, "%s\t%s\t%t\t%t\t%s\t%.1f\t%.1f\t%s\n",
					row.Task, row.ID, row.Correct, row.OnTime, money(row.CostUSD), row.FirstMS, row.TotalMS, row.Failure)
			}
			return tab.Flush()
		}
		fmt.Fprintf(w, "\n%d task observations. Add -rows to inspect individual grades or -json to export.\n", len(report.Rows))
		return nil
	case "cancel", "profile", "feedback":
		if id == "" {
			return errors.New("provide -id")
		}
		input := map[string]any{"id": id}
		if sub == "profile" {
			if mode != "shadow" && mode != "pilot" && mode != "off" {
				return errors.New("choose -mode shadow, pilot or off")
			}
			input["mode"] = mode
		}
		if sub == "feedback" {
			if !explicit["correct"] {
				return errors.New("provide -correct=true or -correct=false explicitly")
			}
			input["correct"] = correct
		}
		var out any
		if err := c.call("tests/"+sub, input, &out); err != nil {
			return err
		}
		if *asJSON {
			return writeComparisonJSON(w, out)
		}
		switch sub {
		case "cancel":
			fmt.Fprintf(w, "Cancellation requested for %s. Use llmr compare status for progress.\n", id)
		case "profile":
			fmt.Fprintf(w, "Routing profile mode set to %s.\n", mode)
		case "feedback":
			fmt.Fprintf(w, "Recorded correctness feedback for %s.\n", id)
		}
	}
	return nil
}

func readComparisonCases(path string) ([]pilot.Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("unable to open the private cases file")
	}
	defer f.Close()
	const maximum = 6 << 20
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maximum {
		return nil, errors.New("provide a regular JSON file under 6 MiB")
	}
	dec := json.NewDecoder(io.LimitReader(f, maximum+1))
	dec.DisallowUnknownFields()
	var cases []pilot.Case
	if err := dec.Decode(&cases); err != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("private file must contain a JSON array of group, document and answer objects")
	}
	return cases, nil
}

type comparisonStatus struct {
	Runs    []gateway.Run   `json:"runs"`
	Profile json.RawMessage `json:"profile"`
	Quotas  []gateway.Quota `json:"quotas"`
}

func (c client) runComparison(w io.Writer, token string, noWait, asJSON bool) error {
	var run gateway.Run
	if err := c.call("tests/run", map[string]string{"token": token}, &run); err != nil {
		return err
	}
	if !noWait && run.Status == "running" {
		if !asJSON {
			fmt.Fprintf(w, "Comparison %s started with %d calls.\n", run.ID, run.Calls)
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for run.Status == "running" {
			select {
			case <-c.ctx.Done():
				return c.ctx.Err()
			case <-ticker.C:
			}
			var status comparisonStatus
			if err := c.call("tests", nil, &status); err != nil {
				if c.ctx.Err() != nil {
					return c.ctx.Err()
				}
				return fmt.Errorf("comparison %s started. Check its status. %w", run.ID, err)
			}
			found := false
			for _, current := range status.Runs {
				if current.ID != run.ID {
					continue
				}
				if !asJSON && current.Status == "running" && current.Done != run.Done {
					fmt.Fprintf(w, "Progress  %d/%d\n", current.Done, current.Calls)
				}
				run, found = current, true
				break
			}
			if !found {
				return fmt.Errorf("comparison %s is no longer in recent runs. Check llmr compare report -id %s", run.ID, run.ID)
			}
		}
	}
	if asJSON {
		if err := writeComparisonJSON(w, run); err != nil {
			return err
		}
	} else {
		printComparisonRun(w, run)
	}
	if run.Status != "running" && run.Status != "complete" {
		return fmt.Errorf("comparison %s ended %s", run.ID, run.Status)
	}
	return nil
}

func writeComparisonJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func money(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return fmt.Sprintf("$%.9f", *v)
}

func printQuote(w io.Writer, q gateway.Quote) error {
	fmt.Fprintf(w, "%s comparison preview\n\n%d calls across %d fixtures\nCap  %s   Ceiling  %s\nFirst token  %d ms   Completion  %d ms   Output  %d tokens\n\n",
		q.Suite, q.Calls, len(q.Tasks), money(&q.Cap), money(&q.Ceiling), q.First, q.Total, q.Limit)
	if q.Suite == "study" {
		fmt.Fprintf(w, "%d distinct groups. Offline replay requires at least two.\n", q.Groups)
		fmt.Fprintln(w, "Private development. Starting this run makes its vendor/template groups and documents unavailable for qualification. Use fresh groups and documents for a future holdout.")
		fmt.Fprintln(w)
	}
	for i, m := range q.Models {
		role := "Challenger"
		if i == 0 {
			role = "Reference"
		}
		location := "remote"
		if m.Local {
			location = "local"
		}
		fmt.Fprintf(w, "%s  %s (%s)\n  Model  %s  ·  %s (%s)\n  Revision  %s\n  Price per million tokens  %s input / %s output    Ceiling  %s\n",
			role, m.Label, m.ID, m.Model, m.Origin, location, m.Revision, money(&m.InputRate), money(&m.OutputRate), money(&m.Ceiling))
	}
	families := map[string][]string{}
	for _, task := range q.Tasks {
		families[task.Family] = append(families[task.Family], task.ID)
	}
	names := make([]string, 0, len(families))
	for name := range families {
		names = append(names, name)
	}
	sort.Strings(names)
	fmt.Fprintln(w, "\nFixtures")
	for _, name := range names {
		ids := families[name]
		fmt.Fprintf(w, "  %s (%d)\n", name, len(ids))
		for offset := 0; offset < len(ids); offset += 6 {
			fmt.Fprintf(w, "    %s\n", strings.Join(ids[offset:min(offset+6, len(ids))], "  "))
		}
	}
	if !q.WithinCap || q.Token == "" {
		fmt.Fprintln(w, "\nThe ceiling exceeds the cap. Preview new settings before starting.")
		return nil
	}
	fmt.Fprintf(w, "\nApproval token expires %s\nRun only after reviewing the exact fixtures (preview -json).\n\n  llmr compare run -token %s\n",
		q.Expires.Local().Format(time.RFC3339), q.Token)
	return nil
}

func printComparisonRun(w io.Writer, run gateway.Run) {
	fmt.Fprintf(w, "\n%s  ·  %s  ·  %s\nCalls  %d/%d    Total  %s    Held  %s    Ceiling  %s\n%s\n",
		run.ID, run.Suite, run.Status, run.Done, run.Calls, money(run.Cost), money(&run.Held), money(&run.Ceiling), run.Detail)
	if run.Suite == "demo" {
		fmt.Fprintln(w, "Simulated example. No provider calls or qualifying evidence.")
	} else if run.Suite == "study" {
		fmt.Fprintln(w, "Private development evidence. Groups and documents used here are unavailable for qualification.")
	}
	if len(run.Scores) > 0 {
		fmt.Fprintln(w, "\nWorkload results")
		tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tab, "FAMILY\tMODEL\tCORRECT\tON TIME\tSUCCESS\tCOST/SUCCESS\tUNKNOWN\tP95 FIRST/TOTAL")
		labels := map[string]string{}
		for _, model := range run.Models {
			labels[model.ID] = model.Label
		}
		for _, s := range run.Scores {
			fmt.Fprintf(tab, "%s\t%s\t%d/%d\t%d/%d\t%d/%d\t%s\t%d\t%.0f / %.0f ms\n",
				s.Family, labels[s.ID], s.Correct, s.Tasks, s.OnTime, s.Tasks, s.Successful, s.Tasks, money(s.PerSuccessUSD), s.Unknown, s.P95FirstMS, s.P95TotalMS)
		}
		_ = tab.Flush()
		for _, s := range run.Scores {
			fmt.Fprintf(w, "\n%s / %s\n  Lower bounds  %.2f%% correct, %.2f%% on time\n  Total  %s\n  %s\n",
				s.Family, labels[s.ID], 100*s.QualityLower, 100*s.TimelyLower, money(s.TotalUSD), s.Reason)
			if len(run.Models) > 0 && s.ID != run.Models[0].ID {
				fmt.Fprintf(w, "  Pairs  %d both, %d challenger only, %d reference only, %d neither\n  Upper accuracy loss  %.2f%%\n",
					s.Both, s.OnlyCandidate, s.OnlyReference, s.Neither, 100*s.LossUpper)
				if s.Savings != nil {
					fmt.Fprintf(w, "  Savings per success  %.2f%%\n", 100*(*s.Savings))
				}
				if s.BreakEven != nil {
					fmt.Fprintf(w, "  Break-even  %d future successes\n", *s.BreakEven)
				}
			}
		}
	}
	fmt.Fprintf(w, "\nEligible for restricted routing  %t\n%s\n", run.Eligible, run.Reason)
	if run.Status == "complete" && (run.Suite == "demo" || run.Suite == "screen" || run.Suite == "pilot" || run.Suite == "study" && run.Groups != 1) {
		fmt.Fprintf(w, "\nExplore offline routing scenarios with llmr lab replay -id %s\n", run.ID)
	}
}

func printComparisonStatus(w io.Writer, status comparisonStatus) error {
	fmt.Fprintln(w, "Recent comparisons")
	tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tab, "ID\tSUITE\tSTATUS\tCALLS\tTOTAL\tELIGIBLE")
	for _, run := range status.Runs {
		fmt.Fprintf(tab, "%s\t%s\t%s\t%d/%d\t%s\t%t\n", run.ID, run.Suite, run.Status, run.Done, run.Calls, money(run.Cost), run.Eligible)
	}
	if err := tab.Flush(); err != nil {
		return err
	}
	if len(status.Runs) == 0 {
		fmt.Fprintln(w, "No comparisons yet. Try llmr compare demo.")
	}
	fmt.Fprintln(w, "\nRouting profile")
	var profile struct {
		Version     string   `json:"version"`
		RunID       string   `json:"run_id"`
		Reference   string   `json:"reference"`
		Candidate   string   `json:"candidate"`
		Mode        string   `json:"mode"`
		Percent     int      `json:"percent"`
		Reason      string   `json:"reason"`
		ExpiresAt   string   `json:"expires_at"`
		Origin      string   `json:"origin"`
		Estimate    *float64 `json:"estimate_usd"`
		Example     string   `json:"example"`
		ShadowCount int      `json:"shadow_count"`
		Limit       int      `json:"max_tokens"`
	}
	if json.Unmarshal(status.Profile, &profile) == nil && profile.Version != "" {
		fmt.Fprintf(w, "%s  ·  %s  ·  %d%%\nRun  %s\nReference  %s\nCandidate  %s\nExpires  %s\n%s\n", profile.Version, profile.Mode, profile.Percent, profile.RunID, profile.Reference, profile.Candidate, profile.ExpiresAt, profile.Reason)
		if profile.Mode == "shadow" {
			fmt.Fprintf(w, "Completed shadow requests  %d\n", profile.ShadowCount)
			if profile.ShadowCount == 0 {
				fmt.Fprintf(w, "\nOptional check · one request to %s · up to %d output tokens · maximum estimate %s\n%s\n\nTo send this sample, run llmr compare sample -version %s\n", profile.Origin, profile.Limit, money(profile.Estimate), profile.Example, profile.Version)
			}
		}
	} else {
		fmt.Fprintln(w, "Fixed reference routing")
	}
	fmt.Fprintln(w, "Inspect staged invoice rollout evidence and reviews with llmr rollout status.")
	fmt.Fprintln(w, "\nProvider quotas")
	if len(status.Quotas) == 0 {
		fmt.Fprintln(w, "No current quota signals. Remaining quotas are unknown.")
	}
	for _, q := range status.Quotas {
		fmt.Fprintf(w, "%s  ·  %s requests / %s tokens remaining  ·  blocked %t\n", q.ID, quotaAmount(q.Requests), quotaAmount(q.Tokens), q.Blocked)
		if q.ResetAt != nil {
			fmt.Fprintf(w, "  Reset %s\n", q.ResetAt.Local().Format(time.RFC3339))
		}
	}
	return nil
}

func quotaAmount(n *int64) string {
	if n == nil {
		return "unknown"
	}
	return fmt.Sprint(*n)
}
