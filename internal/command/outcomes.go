package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"llmr.local/internal/gateway"
)

const outcomesHelp = `LLMR  ·  Application outcomes

  llmr outcomes status [-json]                             Inspect live evidence and grader access
  llmr outcomes demo [-json]                               Explore simulated read-only evidence
  llmr outcomes issue -version PROFILE -evaluator VERSION [-replace GRANT]
                                                            Issue or rotate a scoped grader key
  llmr outcomes revoke -version PROFILE -grant GRANT        Revoke the exact grader grant
  llmr outcomes check -expected FILE -actual FILE            Compare two invoice answers locally (add -h for reporting)
  llmr outcomes report -decision ID -task TASK -evaluator VERSION -result RESULT
                      [-port 8787] [-json]                  Report one application outcome

Use llmr outcomes -dir PATH <command> for administrative commands.
Issue prints the grader key once. Capture stdout in LLMR_GRADER_KEY and keep it private.
For rotation, find the current grant ID in status and pass it to -replace.
Report uses port 8787 by default and requires no admin state directory.
Use LLMR_KEY for helpful or unhelpful ratings and LLMR_GRADER_KEY for correct or incorrect grades.
Pass the original opaque task ID from X-LLMR-Task and receipt from X-LLMR-Decision-ID.
Report only a completed result checked independently in your application.
An incorrect grade can pause the active rollout. Advancing stages still requires approval.
`

func runOutcomes(ctx context.Context, args []string, w io.Writer) error {
	global := flag.NewFlagSet("llmr outcomes", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	dir := global.String("dir", defaultDir(), "private state directory")
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(w, outcomesHelp)
			return nil
		}
		return errors.New("check arguments with llmr outcomes -h")
	}
	args = global.Args()
	if len(args) == 0 || args[0] == "help" {
		fmt.Fprint(w, outcomesHelp)
		return nil
	}
	sub := args[0]
	if sub == "check" {
		return checkInvoiceOutcome(ctx, args[1:], w)
	}
	f := flag.NewFlagSet("llmr outcomes "+sub, flag.ContinueOnError)
	// Do not echo mistyped options or user-supplied argument values.
	f.SetOutput(io.Discard)
	var asJSON bool
	var version, evaluator, grant, decision, task, result string
	var port int
	switch sub {
	case "status", "demo":
		f.BoolVar(&asJSON, "json", false, "output JSON")
	case "issue":
		f.StringVar(&version, "version", "", "current profile version")
		f.StringVar(&grant, "replace", "", "current grant ID to rotate")
		f.StringVar(&evaluator, "evaluator", "", "evaluator version")
	case "revoke":
		f.StringVar(&version, "version", "", "current profile version")
		f.StringVar(&grant, "grant", "", "current grant ID to revoke")
	case "report":
		f.StringVar(&decision, "decision", "", "decision receipt ID")
		f.StringVar(&task, "task", "", "original task ID")
		f.StringVar(&evaluator, "evaluator", "", "evaluator version")
		f.StringVar(&result, "result", "", "helpful, unhelpful, correct or incorrect")
		f.IntVar(&port, "port", 8787, "loopback port")
		f.BoolVar(&asJSON, "json", false, "output JSON")
	default:
		return errors.New("unknown outcomes command. Run llmr outcomes -h")
	}
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(w, outcomesHelp)
			return nil
		}
		return errors.New("check arguments with llmr outcomes -h")
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments. Run llmr outcomes -h")
	}
	if sub == "issue" || sub == "revoke" {
		if strings.TrimSpace(version) == "" || strings.TrimSpace(version) != version {
			return errors.New("provide the exact -version from llmr outcomes status")
		}
		if (sub == "revoke" && grant == "") || strings.TrimSpace(grant) != grant {
			return errors.New("provide the exact grant ID from llmr outcomes status")
		}
		if sub == "issue" {
			// An empty replacement ID would otherwise request initial issuance.
			replacing := false
			f.Visit(func(f *flag.Flag) { replacing = replacing || f.Name == "replace" })
			if replacing && grant == "" {
				return errors.New("provide the exact -replace grant ID from llmr outcomes status")
			}
		}
	}
	if sub == "issue" && !gateway.ValidEvaluatorVersion(evaluator) {
		return errors.New("provide -evaluator with 1 to 64 letters, digits, dots, underscores or hyphens, starting with a letter or digit")
	}
	if sub == "report" {
		return submitLocalOutcome(ctx, port, gateway.OutcomeRequest{DecisionID: decision, TaskID: task, EvaluatorVersion: evaluator, Result: result}, asJSON, w)
	}
	h := outcomeClient()
	defer h.CloseIdleConnections()
	ctl, err := readControl(*dir)
	if err != nil {
		return err
	}
	base := ctl.base() + "/admin/outcomes"
	switch sub {
	case "status", "demo":
		if sub == "demo" {
			base += "?demo=1"
		}
		var status gateway.OutcomeStatus
		if err := callOutcome(ctx, h, base, ctl.Token, nil, &status); err != nil {
			return err
		}
		if status.Simulation != (sub == "demo") {
			return errors.New("the gateway returned unexpected simulation status")
		}
		if asJSON {
			return writeComparisonJSON(w, status)
		}
		return printOutcomeStatus(w, status)
	case "issue":
		var issued struct {
			Key            string `json:"key"`
			Grant          string `json:"grant_id"`
			Evaluator      string `json:"evaluator_version"`
			ProfileVersion string `json:"profile_version"`
		}
		in := map[string]string{"profile_version": version, "grant_id": grant, "evaluator_version": evaluator}
		if err := callOutcome(ctx, h, base+"/issue", ctl.Token, in, &issued); err != nil {
			return err
		}
		if !validOutcomeSecret(issued.Key) || issued.Grant == "" || issued.ProfileVersion != version || issued.Evaluator != evaluator {
			return errors.New("the gateway could not confirm issuance. Inspect llmr outcomes status")
		}
		_, err = fmt.Fprintln(w, issued.Key)
		return err
	case "revoke":
		var ack struct {
			OK bool `json:"ok"`
		}
		in := map[string]string{"profile_version": version, "grant_id": grant}
		if err := callOutcome(ctx, h, base+"/revoke", ctl.Token, in, &ack); err != nil {
			return err
		}
		if !ack.OK {
			return errors.New("the gateway could not confirm revocation. Inspect llmr outcomes status")
		}
		_, err = fmt.Fprintln(w, "Grader grant revoked. Inspect llmr outcomes status for current access.")
		return err
	}
	return nil
}

func outcomeClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	return &http.Client{
		Transport: tr,
		Timeout:   20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func submitLocalOutcome(ctx context.Context, port int, in gateway.OutcomeRequest, asJSON bool, w io.Writer) error {
	if port < 1 || port > 65535 {
		return errors.New("choose a loopback -port between 1 and 65535")
	}
	if strings.TrimSpace(in.DecisionID) == "" || strings.TrimSpace(in.DecisionID) != in.DecisionID || len(in.DecisionID) > 128 {
		return errors.New("provide -decision with the receipt ID from X-LLMR-Decision-ID")
	}
	if !gateway.ValidOutcomeTask(in.TaskID) {
		return errors.New("provide the original -task from X-LLMR-Task (1 to 256 visible ASCII characters without edge spaces)")
	}
	if !gateway.ValidEvaluatorVersion(in.EvaluatorVersion) {
		return errors.New("provide -evaluator with the version configured in Outcomes")
	}
	h := outcomeClient()
	defer h.CloseIdleConnections()
	return reportOutcome(ctx, h, control{Port: port}.base(), in, asJSON, w)
}

func validOutcomeSecret(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		if r < '!' || r > '~' {
			return false
		}
	}
	return true
}

func reportOutcome(ctx context.Context, h *http.Client, base string, input gateway.OutcomeRequest, asJSON bool, w io.Writer) error {
	var env, source string
	switch input.Result {
	case "helpful", "unhelpful":
		env, source = "LLMR_KEY", "rating"
	case "correct", "incorrect":
		env, source = "LLMR_GRADER_KEY", "grader"
	default:
		return errors.New("choose -result helpful, unhelpful, correct or incorrect")
	}
	key := os.Getenv(env)
	if !validOutcomeSecret(key) {
		return fmt.Errorf("set %s in your environment", env)
	}
	var ack gateway.OutcomeAck
	if err := callOutcome(ctx, h, base+"/llmr/v1/outcomes", key, input, &ack); err != nil {
		return err
	}
	if ack.Source != source || (ack.Status != "recorded" && ack.Status != "duplicate" && ack.Status != "corrected") {
		return errors.New("the gateway returned an unexpected outcome acknowledgement")
	}
	if asJSON {
		return writeComparisonJSON(w, ack)
	}
	fmt.Fprintf(w, "Outcome %s · %s\n", ack.Status, ack.Source)
	fmt.Fprintf(w, "Counted toward stage correctness reviews  %t\n", ack.Counted)
	if ack.Paused {
		fmt.Fprintln(w, "Rollout paused. Ask the operator to review the rollout status.")
	}
	return nil
}

// Only recognized error codes inform the message. Never echo a server error
// body which could include credentials or task identifiers supplied by the caller.
func callOutcome(ctx context.Context, h *http.Client, url, key string, input, output any) error {
	method := http.MethodGet
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return errors.New("could not encode outcome request")
		}
		method, body = http.MethodPost, bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return errors.New("could not prepare local outcome request")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	res, err := h.Do(req)
	if err != nil {
		return errors.New("gateway unreachable. Check that llmr start is running on the selected port")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(res.Body, 12<<20)).Decode(output); err != nil {
			return errors.New("invalid response from the local outcomes endpoint")
		}
		return nil
	case http.StatusBadRequest:
		return errors.New("gateway rejected the outcome request. Check the required fields and evaluator version")
	case http.StatusUnauthorized:
		return errors.New("gateway rejected the key. Check current credentials")
	case http.StatusForbidden:
		return errors.New("key cannot submit this outcome or perform the requested operation")
	case http.StatusNotFound:
		return errors.New("outcome endpoint or completed task unavailable. Check the receipt and original task ID")
	case http.StatusConflict:
		var problem struct {
			Error struct {
				Code string `json:"code"`
			}
		}
		if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&problem) == nil {
			switch problem.Error.Code {
			case "grant_changed":
				return errors.New("rollout or grader grant changed. Run llmr outcomes status for the current IDs")
			case "evaluator_locked":
				return errors.New("evaluator version is locked for this activation. Use the version from llmr outcomes status")
			case "evaluator_changed":
				return errors.New("use the evaluator version associated with LLMR_GRADER_KEY")
			case "rating_exists":
				return errors.New("this decision already has a different rating")
			case "already_reviewed":
				return errors.New("this decision is already reviewed or the rollout is paused")
			case "profile_blocked", "profile_changed":
				return errors.New("rollout changed or is unavailable. Ask the operator to check the current rollout")
			}
		}
		return errors.New("outcome conflicts with existing evidence or current access. Check the rollout and current grant")
	default:
		return fmt.Errorf("gateway replied HTTP %d", res.StatusCode)
	}
}

func printOutcomeStatus(w io.Writer, status gateway.OutcomeStatus) error {
	fmt.Fprintln(w, "Application outcomes  ·  Ratings and correctness reviews")
	if status.Simulation {
		fmt.Fprintln(w, "Simulated example. Read-only evidence with zero provider calls.")
	}
	fmt.Fprintf(w, "\nEndpoint        %s\nRollout         %s", status.Endpoint, status.Mode)
	if status.ProfileVersion != "" {
		fmt.Fprintf(w, "  ·  %d%%  ·  %s", status.Percent, status.ProfileVersion)
	}
	fmt.Fprintln(w)
	if status.Expires != nil {
		fmt.Fprintf(w, "Expires         %s\n", status.Expires.Local().Format(time.RFC3339))
	}
	fmt.Fprintf(w, "\nApplication ratings  (retained)\n  Helpful  %d    Unhelpful  %d\n", status.Helpful, status.Unhelpful)
	if status.Percent > 0 {
		fmt.Fprintf(w, "\nStage correctness reviews\n  Reviewed  %d/%d    Grader  %d    Operator  %d    Awaiting review  %d\n",
			status.Reviewed, status.Target, status.Graded, status.Reviewed-status.Graded, status.Pending)
	} else {
		fmt.Fprintln(w, "An approved invoice pilot is required for correctness reviews. Start in Compare.")
	}
	fmt.Fprintln(w, "App ratings never change routing. An incorrect grade pauses the rollout.")
	fmt.Fprintln(w, "\nGrader access")
	if status.GrantID != "" && status.Mode == "pilot" {
		fmt.Fprintf(w, "  Active grant  %s\n", status.GrantID)
	} else if status.GrantID != "" {
		fmt.Fprintf(w, "  Grant  %s  (unavailable, rollout %s)\n", status.GrantID, status.Mode)
	} else {
		fmt.Fprintln(w, "  No active grant.")
	}
	if status.EvaluatorVersion != "" {
		fmt.Fprintf(w, "  Evaluator  %s", status.EvaluatorVersion)
		if status.Locked {
			fmt.Fprint(w, "  (locked for this activation)")
		}
		fmt.Fprintln(w)
	}
	if status.Mode == "pilot" && !status.Simulation && status.ProfileVersion != "" {
		capture := "$env:LLMR_GRADER_KEY = %s"
		if runtime.GOOS != "windows" {
			capture = `export LLMR_GRADER_KEY="$(%s)"`
		}
		if status.GrantID == "" {
			evaluator := status.EvaluatorVersion
			if evaluator == "" {
				evaluator = "VERSION"
			}
			cmd := fmt.Sprintf("llmr outcomes issue -version %s -evaluator %s", status.ProfileVersion, evaluator)
			fmt.Fprintf(w, "  Issue key  %s\n", fmt.Sprintf(capture, cmd))
		} else {
			cmd := fmt.Sprintf("llmr outcomes issue -version %s -evaluator %s -replace %s",
				status.ProfileVersion, status.EvaluatorVersion, status.GrantID)
			fmt.Fprintf(w, "  Rotate key  %s\n", fmt.Sprintf(capture, cmd))
		}
	}
	if !status.Simulation && status.GrantID != "" && status.ProfileVersion != "" {
		fmt.Fprintf(w, "  Revoke  llmr outcomes revoke -version %s -grant %s\n", status.ProfileVersion, status.GrantID)
	}
	fmt.Fprintln(w, "\nRecent outcomes")
	if len(status.Events) == 0 {
		fmt.Fprintln(w, "No outcomes recorded.")
		return nil
	}
	tab := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tab, "RECEIPT\tSOURCE\tEVALUATOR\tRESULT\tSTAGE\tSAMPLED\tAT")
	const limit = 10
	for _, event := range status.Events[:min(limit, len(status.Events))] {
		stage := "—"
		if event.Percent > 0 {
			stage = fmt.Sprintf("%d%%", event.Percent)
		}
		evaluator := event.EvaluatorVersion
		if evaluator == "" {
			evaluator = "—"
		}
		fmt.Fprintf(tab, "%s\t%s\t%s\t%s\t%s\t%t\t%s\n", event.DecisionID, event.Source, evaluator, event.Result,
			stage, event.Sampled, event.At.Local().Format(time.RFC3339))
	}
	if err := tab.Flush(); err != nil {
		return err
	}
	if len(status.Events) > limit {
		fmt.Fprintf(w, "Showing the latest %d of %d. Add -json for all retained outcomes.\n", limit, len(status.Events))
	}
	return nil
}
