package command

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"

	"llmr.local/internal/gateway"
	"llmr.local/pkg/route"
)

const conformanceHelp = `LLMR  ·  Adapter conformance

  llmr conformance preview -id ID [-cap-usd USD] [-json]
  llmr conformance run -id ID -cap-usd USD [-json]

Select a connection from llmr models. Preview contacts only the gateway.
Run requires both token prices and an explicit nonnegative spending cap.
It sends the protocol's synthetic verification request(s) and verifies the
connection on success. Inspect Activity for the request receipts.
Use llmr conformance -dir PATH <command> to select a gateway state directory.
`

type conformancePhase struct {
	Endpoint   string `json:"endpoint"`
	InputUnits int    `json:"input_units_ceiling,omitempty"`
	MaxOutput  int    `json:"max_output_tokens,omitempty"`
	Minimum    string `json:"minimum"`
}

type conformanceReport struct {
	SchemaVersion      int                `json:"schema_version"`
	Status             string             `json:"status"`
	ID                 string             `json:"id"`
	Revision           string             `json:"revision,omitempty"`
	Protocol           string             `json:"protocol,omitempty"`
	Model              string             `json:"model,omitempty"`
	Destination        string             `json:"destination,omitempty"`
	Local              bool               `json:"local"`
	PreviouslyVerified bool               `json:"previously_verified"`
	Phases             []conformancePhase `json:"phases"`
	CapUSD             *float64           `json:"cap_usd"`
	CeilingUSD         *float64           `json:"ceiling_usd"`
	WithinCap          *bool              `json:"within_cap"`
	Assumptions        []string           `json:"assumptions"`
	Reason             string             `json:"reason,omitempty"`
}

func conformancePhases(m route.Model) []conformancePhase {
	limit := 128
	if m.Protocol == "chat" {
		limit = 32
	}
	if m.OutputLimit > 0 {
		limit = min(m.OutputLimit, limit)
	}
	const units = 16384
	switch m.Protocol {
	case "chat":
		return []conformancePhase{
			{"/chat/completions", units, limit, "Stream nonempty text with stop finish and a final [DONE] marker."},
		}
	case "responses":
		return []conformancePhase{
			{"/responses", units, limit, "Complete a streamed llmr_check function call with empty arguments and a usable call ID."},
			{"/responses", units, limit, "Accept the matching replayed function result, then complete with the exact word ready."},
		}
	case "messages":
		return []conformancePhase{
			{"/messages/count_tokens", units, 0, "Return a positive input token count."},
			{"/messages", units, limit, "Complete a streamed llmr_check tool use with empty input, a usable tool-use ID, tool_use stop reason and valid usage."},
			{"/messages", units, limit, "Accept the matching tool result, then complete with the exact word ready, end_turn stop reason and valid usage."},
		}
	default:
		return []conformancePhase{}
	}
}

func (c client) conformance(args []string, w io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(w, conformanceHelp)
		return nil
	}
	sub := args[0]
	if sub != "run" && sub != "preview" {
		return errors.New("unknown conformance command. Run llmr conformance -h")
	}
	f := flag.NewFlagSet("llmr conformance "+sub, flag.ContinueOnError)
	f.SetOutput(w)
	id := f.String("id", "", "model connection ID")
	capUSD := f.Float64("cap-usd", 0, "explicit total USD spending cap")
	asJSON := f.Bool("json", false, "output JSON")
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 || *id == "" {
		return errors.New("provide -id from llmr models")
	}
	explicitCap := false
	f.Visit(func(v *flag.Flag) {
		if v.Name == "cap-usd" {
			explicitCap = true
		}
	})
	report := conformanceReport{SchemaVersion: 1, ID: *id, Status: "preview", Phases: []conformancePhase{}}
	report.Assumptions = []string{
		"The ceiling uses configured token rates and bounded synthetic generation requests.",
		"Measured usage and timing are available in Activity. Missing measurements stay unknown.",
		"The probe covers basic wire compatibility. Quality, broader protocol coverage and actual provider billing require separate evidence.",
	}
	if math.IsNaN(*capUSD) || math.IsInf(*capUSD, 0) || *capUSD < 0 || sub == "run" && !explicitCap {
		report.Status = "blocked"
		report.Reason = "Provide an explicit nonnegative -cap-usd for a run."
		return printConformance(w, report, *asJSON)
	}
	if explicitCap {
		report.CapUSD = capUSD
	}
	var state gateway.State
	if err := c.call("state", nil, &state); err != nil {
		report.Status = "failed"
		report.Reason = "Unable to read gateway state."
		return printConformance(w, report, *asJSON)
	}
	for _, m := range state.Models {
		if m.ID != *id {
			continue
		}
		report.Model = m.Model
		report.Protocol = m.Protocol
		report.Revision = m.Revision
		report.Local = m.Local
		report.PreviouslyVerified = m.Verified
		report.Phases = conformancePhases(m)
		if m.Protocol == "messages" {
			report.Assumptions = append(report.Assumptions, "The token-count call is assumed unbilled.")
		}
		decision, planErr := route.Plan(state.Profile, []route.Model{m}, *id)
		report.Destination = decision.Destination
		ceiling, priceErr := gateway.ProbeCeiling(m)
		if priceErr == nil {
			report.CeilingUSD = &ceiling
			if explicitCap {
				within := ceiling <= *capUSD
				report.WithinCap = &within
			}
		}
		switch {
		case m.Kind == "demo" || m.ID == "demo" || len(report.Phases) == 0:
			report.Reason = "Choose a real Chat Completions, Responses or Messages connection."
		case planErr != nil:
			report.Reason = planErr.Error()
		case priceErr != nil:
			report.Reason = "Configure valid input and output token prices, using zero explicitly for free requests."
		case m.Revision == "":
			report.Reason = "Refresh the connection configuration before conformance so the gateway can check its revision."
		case report.WithinCap != nil && !*report.WithinCap:
			report.Reason = "The requested cap is below the estimated token charge ceiling."
		}
		if report.Reason != "" {
			report.Status = "blocked"
			return printConformance(w, report, *asJSON)
		}
		if sub == "run" {
			req := struct {
				ID       string   `json:"id"`
				Revision string   `json:"revision"`
				CapUSD   *float64 `json:"cap_usd"`
			}{ID: m.ID, Revision: m.Revision, CapUSD: capUSD}
			var ack struct {
				OK bool `json:"ok"`
			}
			if err := c.call("verify", req, &ack); err != nil || !ack.OK {
				report.Status = "failed"
				report.Reason = "The gateway could not confirm the connection. Review Activity and the connection configuration."
			} else {
				report.Status = "passed"
			}
		}
		return printConformance(w, report, *asJSON)
	}
	report.Status = "blocked"
	report.Reason = "The model connection ID is unavailable."
	return printConformance(w, report, *asJSON)
}

func printConformance(w io.Writer, report conformanceReport, asJSON bool) error {
	if asJSON {
		if err := writeComparisonJSON(w, report); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(w, "Conformance %s · %s\n", report.Status, report.ID)
		if report.Protocol != "" {
			fmt.Fprintf(w, "%s · %s · %s\n", report.Protocol, report.Model, report.Destination)
			for i, phase := range report.Phases {
				fmt.Fprintf(w, "%d. %s — %s\n", i+1, phase.Endpoint, phase.Minimum)
				if phase.MaxOutput > 0 {
					fmt.Fprintf(w, "   Input allowance %d units, output limit %d tokens.\n", phase.InputUnits, phase.MaxOutput)
				}
			}
		}
		if report.CeilingUSD != nil {
			fmt.Fprintf(w, "Estimated token charge ceiling $%.9f.\n", *report.CeilingUSD)
		}
		if report.CapUSD != nil {
			fmt.Fprintf(w, "Approved cap $%.9f.\n", *report.CapUSD)
		}
		if report.Protocol == "messages" {
			fmt.Fprintln(w, "The token-count call is assumed unbilled.")
		}
		switch report.Status {
		case "preview":
			fmt.Fprintln(w, "Preview used gateway state only. Run with an explicit cap to send the verification requests.")
		case "passed":
			fmt.Fprintln(w, "The gateway confirmed the connection. Inspect Activity for measured usage and timing.")
		default:
			fmt.Fprintln(w, report.Reason)
		}
	}
	if report.Status == "blocked" || report.Status == "failed" {
		return errors.New(report.Reason)
	}
	return nil
}
