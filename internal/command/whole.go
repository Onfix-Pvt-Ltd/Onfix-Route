package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"llmr.local/eval"
	"llmr.local/eval/whole"
)

func runWholeTasks(ctx context.Context, dir string, args []string, w io.Writer) error {
	f := flag.NewFlagSet("llmr lab tasks", flag.ContinueOnError)
	f.SetOutput(w)
	configPath := f.String("config", "", "preview two named Chat Completions destinations from a benchmark config")
	live := f.Bool("live", false, "approve live calls within the configured spending ceiling")
	asJSON := f.Bool("json", false, "print the full JSON report")
	outputPath := f.String("out", "", "save JSON to a new private file (never overwrites)")
	f.Usage = func() {
		fmt.Fprintln(w, "LLMR  ·  Whole-task benchmark")
		fmt.Fprintln(w, "Run paired coding and document tasks and check local recovery separately.")
		fmt.Fprintln(w, "The default uses the running local gateway with simulated destinations.")
		fmt.Fprintln(w, "With -config, preview up to 48 calls per destination without a gateway or provider calls.")
		fmt.Fprintln(w, "Add -live only to approve the previewed destinations and spending ceiling.")
		fmt.Fprintln(w, "\nOptions")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments. Run llmr lab tasks -h")
	}
	visited := map[string]bool{}
	f.Visit(func(option *flag.Flag) { visited[option.Name] = true })
	if visited["config"] && strings.TrimSpace(*configPath) == "" {
		return errors.New("-config requires a file path")
	}
	if visited["out"] && strings.TrimSpace(*outputPath) == "" {
		return errors.New("-out requires a file path")
	}
	if *live && *configPath == "" {
		return errors.New("-live requires -config")
	}
	var cfg eval.Config
	var preview eval.Preview
	var ctl control
	var err error
	if *configPath != "" {
		cfg, err = eval.ReadConfig(*configPath)
		if err != nil {
			return err
		}
		preview, err = whole.Preview(cfg)
		if err != nil {
			return err
		}
		if *live && !preview.WithinCap {
			return errors.New("estimated ceiling exceeds the configured cap. No provider calls sent")
		}
	} else {
		ctl, err = readControl(dir)
		if err != nil {
			return err
		}
	}

	// Reserve the exact export filename before making any benchmark requests.
	// O_EXCL prevents replacing a config file, existing report, or symlink.
	var file *os.File
	var closed, saved bool
	if *outputPath != "" {
		file, err = os.OpenFile(*outputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return fmt.Errorf("could not create new report file: %w", err)
		}
		info, statErr := file.Stat()
		defer func() {
			if !closed {
				file.Close()
			}
			if !saved && info != nil {
				// On failure, remove only our empty reservation. Preserve
				// any partially written report or replacement file.
				current, err := os.Lstat(*outputPath)
				if err == nil && current.Size() == 0 && os.SameFile(info, current) {
					os.Remove(*outputPath)
				}
			}
		}()
		if statErr != nil || !info.Mode().IsRegular() {
			return errors.New("-out requires a new regular file")
		}
	}

	var value any
	var summary func(io.Writer) error
	var runErr error
	if *configPath != "" && !*live {
		value = preview
		summary = func(w io.Writer) error { return printWholePreview(w, preview) }
	} else {
		var report whole.Report
		if *live {
			report, runErr = whole.Live(ctx, cfg)
			// Preserve a partial report with incurred charges if a live run stops.
			if runErr != nil && report.Schema == "" {
				return runErr
			}
		} else {
			h := outcomeClient()
			defer h.CloseIdleConnections()
			c := client{ctl, h, ctx}
			if err := c.call("lab/tasks", struct{}{}, &report); err != nil {
				return err
			}
		}
		if report.Schema != whole.Schema {
			return errors.New("unexpected whole-task benchmark report schema")
		}
		if report.Stopped != "" && runErr == nil {
			runErr = errors.New("whole-task benchmark stopped: " + report.Stopped)
		}
		value = report
		summary = func(w io.Writer) error { return printWholeReport(w, report) }
	}

	if file != nil {
		if err := writeComparisonJSON(file, value); err != nil {
			return err
		}
		err := file.Close()
		closed = true
		if err != nil {
			return err
		}
		saved = true
	}
	if *asJSON {
		err = writeComparisonJSON(w, value)
	} else {
		err = summary(w)
		if err == nil && file != nil {
			_, err = fmt.Fprintln(w, "\nReport saved to", *outputPath)
		}
	}
	if err != nil {
		return err
	}
	return runErr
}

func printWholePreview(w io.Writer, p eval.Preview) error {
	fmt.Fprintln(w, "Whole-task benchmark  ·  Live preview")
	fmt.Fprintf(w, "Deadlines  %d ms first output / %d ms completion. Up to %d output tokens per call.\n", p.FirstMS, p.TotalMS, p.MaxTokens)
	tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tab, "\nDESTINATION\tORIGIN\tMODEL\tMAX CALLS\tCEILING")
	for i, destination := range p.Destinations {
		role := "candidate"
		if i == 1 {
			role = "baseline"
		}
		fmt.Fprintf(tab, "%s (%s)\t%s\t%s\t%d\t$%.6f\n", destination.Name, role, destination.Origin, destination.Model, destination.Calls, float64(destination.Ceiling)/1e6)
	}
	if err := tab.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(w, "\nDeclared ceiling  $%.6f | Cap  $%.6f\n", float64(p.Ceiling)/1e6, float64(p.Cap)/1e6)
	fmt.Fprintf(w, "The estimate assumes up to %d input tokens per call and the supplied prices.\n", p.InputBound)
	fmt.Fprintln(w, "No provider calls sent.")
	if p.WithinCap {
		_, err := fmt.Fprintln(w, "Add -live to approve this run.")
		return err
	}
	_, err := fmt.Fprintln(w, "Estimate exceeds the configured spending cap.")
	return err
}

func printWholeReport(w io.Writer, report whole.Report) error {
	fmt.Fprintln(w, "Whole-task benchmark")
	if report.Simulated {
		fmt.Fprintln(w, "Simulated destinations. Zero provider calls.")
	} else {
		fmt.Fprintf(w, "Live destinations. Declared ceiling $%.6f | Cap $%.6f\n", float64(report.CeilingMicro)/1e6, float64(report.CapMicro)/1e6)
	}
	fmt.Fprintf(w, "%d paired tasks  ·  %d ms first output / %d ms completion deadlines\n", len(report.Rows), report.FirstMS, report.TotalMS)
	c, b := report.Candidate, report.Baseline
	tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tab, "\nMETRIC\t%s (candidate)\t%s (baseline)\n", c.Name, b.Name)
	fmt.Fprintf(tab, "Successful\t%d/%d\t%d/%d\n", c.Successful, c.Tasks, b.Successful, b.Tasks)
	fmt.Fprintf(tab, "Correct\t%d/%d\t%d/%d\n", c.Correct, c.Tasks, b.Correct, b.Tasks)
	fmt.Fprintf(tab, "On time\t%d/%d\t%d/%d\n", c.OnTime, c.Tasks, b.OnTime, b.Tasks)
	fmt.Fprintf(tab, "Total cost\t%s\t%s\n", money(c.TotalUSD), money(b.TotalUSD))
	fmt.Fprintf(tab, "Cost per success\t%s\t%s\n", money(c.PerSuccessUSD), money(b.PerSuccessUSD))
	fmt.Fprintf(tab, "Model calls\t%d\t%d\n", c.Calls, b.Calls)
	fmt.Fprintf(tab, "Edits\t%d\t%d\n", c.Edits, b.Edits)
	// Loopback can be faster than one millisecond. Keep the same precision
	// as the raw trace so a short measured delay never reads as zero.
	ms := func(v *float64) string {
		if v == nil {
			return "unknown"
		}
		return fmt.Sprintf("%.3f", *v)
	}
	fmt.Fprintf(tab, "P95 first / total (ms)\t%s / %s\t%s / %s\n", ms(c.P95FirstMS), ms(c.P95TotalMS), ms(b.P95FirstMS), ms(b.P95TotalMS))
	if err := tab.Flush(); err != nil {
		return err
	}
	both, candidateOnly, baselineOnly, neither := 0, 0, 0, 0
	for _, row := range report.Rows {
		switch {
		case row.Candidate.Success && row.Baseline.Success:
			both++
		case row.Candidate.Success:
			candidateOnly++
		case row.Baseline.Success:
			baselineOnly++
		default:
			neither++
		}
	}
	fmt.Fprintf(w, "Both succeed %d | Candidate only %d | Baseline only %d | Neither %d\n", both, candidateOnly, baselineOnly, neither)
	passed := 0
	for _, check := range report.Checks {
		if check.Passed {
			passed++
		}
	}
	if len(report.Checks) > 0 {
		fmt.Fprintf(w, "\nSeparate recovery checks  %d/%d passed (excluded from scored tasks)\n", passed, len(report.Checks))
	} else {
		fmt.Fprintln(w, "\nSeparate recovery checks  Run llmr lab tasks to exercise local recovery.")
	}
	for _, check := range report.Checks {
		status := "PASS"
		if !check.Passed {
			status = "FAIL"
		}
		fmt.Fprintf(w, "  %s  %s\n", status, check.ID)
	}
	if report.Stopped != "" {
		fmt.Fprintf(w, "\nStopped  %s\n", report.Stopped)
	}
	if report.Finding != "" {
		fmt.Fprintln(w, report.Finding)
	}
	_, err := fmt.Fprintln(w, "Use -json or -out for individual paired task results and turn costs.")
	return err
}
