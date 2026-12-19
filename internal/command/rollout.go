package command

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"llmr.local/internal/gateway"
	"llmr.local/pkg/route"
)

const rolloutHelp = `LLMR  ·  Invoice rollout

  llmr rollout status [-json]                        Inspect live stage evidence
  llmr rollout demo [-scenario ready] [-json]         Explore a read-only example
  llmr rollout advance -version PROFILE -from N -to N  Approve the next stage
  llmr rollout stop -version PROFILE                  Return new jobs to the pin
  llmr rollout feedback -id DECISION -correct=true     Record an independent review
  llmr rollout feedback -id DECISION -correct=false    Freeze rollout after an error

Demo scenarios are ready, collecting, waiting, full and paused.
Use llmr rollout -dir PATH <command> to select a gateway state directory.
Stages increase from 1% to 5%, 25% and 100% only with explicit approval.
Review each receipt against its original task in your application.
`

func (c client) rollout(args []string, w io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(w, rolloutHelp)
		return nil
	}
	sub := args[0]
	f := flag.NewFlagSet("llmr rollout "+sub, flag.ContinueOnError)
	f.SetOutput(w)
	var asJSON bool
	var scenario, version, id, correct string
	var from, to int
	switch sub {
	case "status":
		f.BoolVar(&asJSON, "json", false, "output JSON")
	case "demo":
		f.BoolVar(&asJSON, "json", false, "output JSON")
		f.StringVar(&scenario, "scenario", "ready", "ready, collecting, waiting, full or paused")
	case "advance":
		f.StringVar(&version, "version", "", "current profile version")
		f.IntVar(&from, "from", 0, "current rollout percentage")
		f.IntVar(&to, "to", 0, "next rollout percentage")
	case "stop":
		f.StringVar(&version, "version", "", "current profile version")
	case "feedback":
		f.StringVar(&id, "id", "", "decision receipt ID")
		f.StringVar(&correct, "correct", "", "independently verified correctness, true or false")
	default:
		return errors.New("unknown rollout command. Run llmr rollout -h")
	}
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments. Run llmr rollout -h")
	}
	path := "rollout"
	var input any
	switch sub {
	case "demo":
		switch scenario {
		case "ready", "collecting", "waiting", "full", "paused":
			path += "?demo=" + scenario
		default:
			return errors.New("choose -scenario ready, collecting, waiting, full or paused")
		}
	case "advance":
		if strings.TrimSpace(version) == "" || route.NextPercent(from) == 0 || route.NextPercent(from) != to {
			return errors.New("provide the current -version and adjacent stages -from and -to (1 to 5, 5 to 25, or 25 to 100)")
		}
		path += "/advance"
		input = map[string]any{"version": version, "from": from, "to": to}
	case "stop":
		if strings.TrimSpace(version) == "" {
			return errors.New("provide -version from llmr rollout status")
		}
		path += "/stop"
		input = map[string]string{"version": version}
	case "feedback":
		if strings.TrimSpace(id) == "" {
			return errors.New("provide -id from llmr rollout status")
		}
		if correct != "true" && correct != "false" {
			return errors.New("provide -correct=true or -correct=false explicitly")
		}
		path = "tests/feedback"
		input = map[string]any{"id": id, "correct": correct == "true"}
	}
	if input == nil {
		var status gateway.RolloutStatus
		if err := c.call(path, nil, &status); err != nil {
			return err
		}
		if sub == "demo" && !status.Simulation {
			return errors.New("the gateway did not confirm a simulated example")
		}
		if asJSON {
			return writeComparisonJSON(w, status)
		}
		return printRolloutStatus(w, status)
	}
	var ack struct {
		OK bool `json:"ok"`
	}
	if err := c.call(path, input, &ack); err != nil {
		return err
	}
	if !ack.OK {
		return errors.New("the gateway could not confirm the update. Inspect llmr rollout status")
	}
	switch sub {
	case "advance":
		fmt.Fprintf(w, "Approved the %d%% invoice rollout stage.\n", to)
	case "stop":
		fmt.Fprintln(w, "Rollout stopped. New jobs use the pin.")
	case "feedback":
		fmt.Fprintf(w, "Recorded correctness feedback for %s.\n", id)
		if correct == "false" {
			fmt.Fprintln(w, "An incorrect challenger result freezes the rollout. Review the current status.")
		}
	}
	fmt.Fprintln(w, "Inspect llmr rollout status for current evidence.")
	return nil
}

func printRolloutStatus(w io.Writer, status gateway.RolloutStatus) error {
	fmt.Fprintln(w, "Invoice rollout  ·  Shadow → 1% → 5% → 25% → 100%")
	if status.Simulation {
		fmt.Fprintln(w, "Simulated example. Read-only evidence and zero provider calls.")
	}
	if p := status.Profile; p != nil {
		fmt.Fprintf(w, "\n%s  ·  %d%%  ·  %s\nReference  %s (%s)  ·  %s\nChallenger  %s (%s)  ·  %s\nEvidence expires  %s\n%s\n",
			p.Mode, p.Percent, p.Version, p.ReferenceLabel, p.Reference, p.Origin, p.CandidateLabel, p.Candidate,
			p.CandidateOrigin, p.Expires.Local().Format(time.RFC3339), p.Reason)
		switch p.Mode {
		case "pilot":
			fmt.Fprintf(w, "Invoice pilot is active. Stable allocation selects the challenger for %d%% of eligible stateless tagged invoice tasks.\n", p.Percent)
			fmt.Fprintln(w, "Other jobs use their normal route.")
		case "paused":
			fmt.Fprintln(w, "Rollout paused. New jobs use the pin.")
		case "shadow":
			fmt.Fprintln(w, "Shadow mode observes eligible stateless tagged invoice tasks. New jobs use the pin.")
		}
		fmt.Fprintf(w, "Measured reference cost per success  %s\n", money(&p.Baseline))
		if p.Mode == "shadow" {
			fmt.Fprintf(w, "Completed shadow jobs  %d\n", p.ShadowCount)
			if !status.Simulation {
				fmt.Fprintln(w, "Inspect llmr compare status to review shadow evidence before approving 1%.")
			}
		}
	} else {
		fmt.Fprintln(w, "\nFixed reference routing. New jobs use the pin.")
		if !status.Simulation {
			fmt.Fprintln(w, "Use llmr compare status to inspect qualifying invoice holdouts, or try llmr rollout demo.")
		}
	}
	fmt.Fprintf(w, "\nStage evidence  ·  %d monitored jobs in flight\n", status.InFlight)
	if len(status.Stages) > 0 {
		tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tab, "STAGE\tCOMPLETED\tREVIEWED\tSPEND (USD)\tSTARTED\tLAST SAMPLE")
		for _, stage := range status.Stages {
			last := "pending"
			if stage.LastSample != nil {
				last = stage.LastSample.Local().Format(time.RFC3339)
			}
			fmt.Fprintf(tab, "%d%%\t%d\t%d/%d\t%s\t%s\t%s\n", stage.Percent, stage.Completed,
				stage.Reviewed, route.ReviewTarget, money(&stage.Spend), stage.Started.Local().Format(time.RFC3339), last)
		}
		if err := tab.Flush(); err != nil {
			return err
		}
	} else {
		fmt.Fprintln(w, "No stage observations yet.")
	}
	fmt.Fprint(w, "\nNext step\n")
	if status.Gate.Next > 0 {
		fmt.Fprintf(w, "Target  %d%%    Ready  %t    Reviews remaining  %d/%d\n",
			status.Gate.Next, status.Gate.Ready, status.Gate.Remaining, status.Gate.Needed)
	}
	fmt.Fprintln(w, status.Gate.Reason)
	if status.Gate.ReadyAt != nil {
		fmt.Fprintf(w, "24-hour review window ends  %s\n", status.Gate.ReadyAt.Local().Format(time.RFC3339))
	}
	if status.Gate.Savings != nil {
		fmt.Fprintf(w, "Mean spend reduction versus holdout reference cost per success  %.2f%%\n", 100*(*status.Gate.Savings))
	}
	if p := status.Profile; p != nil && !status.Simulation {
		if p.Mode == "pilot" && status.Gate.Ready && status.Gate.Next > 0 {
			fmt.Fprintf(w, "To explicitly approve new allocation, run llmr rollout advance -version %s -from %d -to %d\n",
				p.Version, p.Percent, status.Gate.Next)
		}
		fmt.Fprintf(w, "To return new jobs to the pin, run llmr rollout stop -version %s\n", p.Version)
	}
	fmt.Fprintln(w, "\nPending correctness reviews")
	if len(status.Reviews) == 0 {
		fmt.Fprintln(w, "No pending receipts.")
	} else {
		fmt.Fprintln(w, "Match each receipt to its original task in your application and independently check the answer. Prompts and answers are not stored.")
		if !status.Simulation {
			fmt.Fprintln(w, "Use llmr rollout feedback -id DECISION -correct=true or -correct=false. An incorrect answer freezes the rollout.")
		}
		tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tab, "RECEIPT\tCOMPLETED\tSTAGE\tFIRST MS\tTOTAL MS\tCOST (USD)")
		for _, review := range status.Reviews {
			fmt.Fprintf(tab, "%s\t%s\t%d%%\t%.0f\t%.0f\t%s\n", review.ID, review.At.Local().Format(time.RFC3339),
				review.Percent, review.FirstMS, review.TotalMS, money(&review.Cost))
		}
		if err := tab.Flush(); err != nil {
			return err
		}
	}
	fmt.Fprintln(w, "\nRecent transitions")
	if len(status.Events) == 0 {
		fmt.Fprintln(w, "No transitions recorded.")
	}
	for _, event := range status.Events {
		fmt.Fprintf(w, "%s  ·  %s → %s  ·  %s\n  %s\n", event.At.Local().Format(time.RFC3339),
			event.From, event.To, event.Version, event.Reason)
	}
	return nil
}
