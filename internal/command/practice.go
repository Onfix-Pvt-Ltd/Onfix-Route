package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"llmr.local/internal/gateway"
)

const practiceHelp = `LLMR  ·  Guided practice simulator

  llmr practice [status]       See your current exercise and choices
  llmr practice start          Begin a new simulated exercise
  llmr practice next           See the choices or continue the current step
  llmr practice next -choice VALUE
                                Try a choice shown by the exercise
  llmr practice hint           Request a hint for the current step
  llmr practice stop           End the exercise early
  llmr practice report         View or export the finished exercise report
  llmr practice clear          Remove the finished exercise and report

Every command accepts -dir PATH and -json. The exercise uses simulated destinations.
`

func runPractice(ctx context.Context, args []string, w io.Writer) error {
	sub := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	if sub == "help" {
		_, err := fmt.Fprint(w, practiceHelp)
		return err
	}
	f := flag.NewFlagSet("llmr practice "+sub, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	dir := f.String("dir", defaultDir(), "private state directory")
	asJSON := f.Bool("json", false, "output JSON")
	var choice string
	switch sub {
	case "status", "start", "hint", "stop", "clear", "report":
	case "next":
		f.StringVar(&choice, "choice", "", "choice value shown by the exercise")
	default:
		return errors.New("unknown practice command. Run llmr practice -h")
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprint(w, practiceHelp)
			return err
		}
		return errors.New("check arguments with llmr practice -h")
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments. Run llmr practice -h")
	}
	if sub == "next" {
		provided := false
		f.Visit(func(option *flag.Flag) { provided = provided || option.Name == "choice" })
		if provided && strings.TrimSpace(choice) == "" {
			return errors.New("use a choice value shown by llmr practice status")
		}
	}
	ctl, err := readControl(*dir)
	if err != nil {
		return err
	}
	h := outcomeClient()
	defer h.CloseIdleConnections()
	c := client{ctl, h, ctx}
	var state gateway.PracticeState
	if err := c.call("practice", nil, &state); err != nil {
		return err
	}
	switch sub {
	case "report":
		if !terminalPractice(state.Status) {
			return errors.New("finish or stop the exercise before viewing its report")
		}
		if *asJSON {
			return writeComparisonJSON(w, state.Report)
		}
		return printPracticeReport(w, state.Report)
	case "start", "clear", "next", "hint", "stop":
		if sub == "start" {
			if state.Status == "running" {
				return errors.New("practice is already running. Use llmr practice to resume or llmr practice stop to finish early")
			}
		} else if sub == "clear" {
			if !terminalPractice(state.Status) {
				return errors.New("finish or stop an exercise before clearing it")
			}
		} else if state.Status != "running" {
			return errors.New("no exercise is running. Use llmr practice status or start")
		}
		action := sub
		if sub == "next" {
			if choice == "" && len(state.Options) != 0 {
				return showPractice(w, state, *asJSON)
			}
			action = state.Step
		}
		input := gateway.PracticeInput{ID: state.ID, Revision: state.Revision, Action: action, Choice: choice}
		state = gateway.PracticeState{}
		if err := c.call("practice", input, &state); err != nil {
			return err
		}
	}
	return showPractice(w, state, *asJSON)
}

func terminalPractice(status string) bool {
	switch status {
	case "complete", "stopped", "expired", "failed":
		return true
	default:
		return false
	}
}

func showPractice(w io.Writer, state gateway.PracticeState, asJSON bool) error {
	if asJSON {
		return writeComparisonJSON(w, state)
	}
	fmt.Fprintf(w, "Practice simulator  ·  %s\n", state.Status)
	for _, line := range []string{state.Title, state.Detail, state.Message, state.Preview} {
		if line != "" {
			fmt.Fprintln(w, line)
		}
	}
	if state.Hint != "" {
		fmt.Fprintln(w, "Hint", state.Hint)
	}
	switch state.Status {
	case "idle":
		_, err := fmt.Fprintln(w, "Run llmr practice start to begin.")
		return err
	case "running":
		for i, step := range state.Report.Steps {
			if step.Key == state.Step {
				fmt.Fprintf(w, "Step %d of %d  ·  %s\n", i+1, len(state.Report.Steps), step.Name)
				if i > 0 {
					fmt.Fprintln(w, state.Report.Steps[i-1].Evidence)
				}
				break
			}
		}
		if state.Destination != "" {
			fmt.Fprintf(w, "Simulated destination  %s\n", state.Destination)
		}
		if len(state.Options) == 0 {
			fmt.Fprintln(w, "  llmr practice next")
		}
		for _, option := range state.Options {
			fmt.Fprintf(w, "\n%s\n", option.Label)
			if option.Detail != "" {
				fmt.Fprintln(w, option.Detail)
			}
			fmt.Fprintf(w, "  llmr practice next -choice %s\n", option.Value)
		}
		_, err := fmt.Fprintln(w, "\nNeed help? Run llmr practice hint. End early with llmr practice stop.")
		return err
	default:
		if terminalPractice(state.Status) {
			_, err := fmt.Fprintln(w, "Run llmr practice report for results, or llmr practice start for another exercise.\nRun llmr practice clear to remove this exercise.")
			return err
		}
		return errors.New("unexpected practice status")
	}
}

func printPracticeReport(w io.Writer, report gateway.PracticeReport) error {
	fmt.Fprintf(w, "Practice simulator report  ·  %s\n", report.Status)
	fmt.Fprintf(w, "Elapsed %.1f s  |  Wrong choices %d  |  Hints %d\n", float64(report.ElapsedMS)/1000, report.WrongChoices, report.Hints)
	fmt.Fprintf(w, "Original practice configuration restored  %t\n", report.Restored)
	for _, step := range report.Steps {
		status := "Incomplete"
		if step.Complete {
			status = "Complete"
		}
		fmt.Fprintf(w, "\n%s  ·  %s\n", step.Name, status)
		fmt.Fprintf(w, "  %.1f s  |  Wrong choices %d  |  Hint used %t\n", float64(step.ElapsedMS)/1000, step.WrongChoices, step.HintUsed)
		if step.Evidence != "" {
			fmt.Fprintf(w, "  %s\n", step.Evidence)
		}
	}
	_, err := fmt.Fprintln(w, "\nUse llmr practice report -json to export the report.")
	return err
}
