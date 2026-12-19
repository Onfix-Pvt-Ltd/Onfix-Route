package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"llmr.local/eval/extract"
	"llmr.local/internal/gateway"
)

const invoiceCheckHelp = `llmr outcomes check -expected FILE -actual FILE
    [-send -decision ID -task TASK -evaluator VERSION [-port 8787]] [-json]

Compare the four fields in two invoice answer JSON files locally.
Use a verified answer from an independent source as the expected file.
The actual file must contain only the model's complete JSON answer.
No gateway or credentials are required for a local check.

With -send, submit the verdict using LLMR_GRADER_KEY for this rollout.
An incorrect result pauses the rollout. Review the decision and task before sending.
Invoice fields and file paths stay on this machine.
`

func readInvoiceAnswer(path string) ([]byte, os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	const limit = 64 << 10
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, nil, errors.New("expected a small invoice file")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil, nil, errors.New("could not read invoice")
	}
	return data, info, nil
}

func checkInvoiceOutcome(ctx context.Context, args []string, w io.Writer) error {
	f := flag.NewFlagSet("check", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	expected := f.String("expected", "", "independently verified answer file")
	actual := f.String("actual", "", "complete model answer file")
	send := f.Bool("send", false, "submit the locally verified verdict")
	decision := f.String("decision", "", "receipt ID")
	task := f.String("task", "", "original opaque task ID")
	evaluator := f.String("evaluator", "", "approved evaluator version")
	port := f.Int("port", 8787, "gateway port")
	asJSON := f.Bool("json", false, "emit JSON")
	if err := f.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(w, invoiceCheckHelp)
		return nil
	} else if err != nil || f.NArg() != 0 || *expected == "" || *actual == "" {
		return errors.New("provide -expected and -actual JSON files. Run llmr outcomes check -h")
	}
	truth, ref, err := readInvoiceAnswer(*expected)
	if err != nil {
		return errors.New("choose a readable expected answer file up to 64 KiB")
	}
	answer, out, err := readInvoiceAnswer(*actual)
	if err != nil {
		return errors.New("choose a readable model answer file up to 64 KiB")
	}
	if os.SameFile(ref, out) {
		return errors.New("choose two distinct files. The expected answer needs an independent source")
	}
	check, err := extract.InvoiceTask("", "independent invoice answer", truth)
	if err != nil {
		return errors.New("invalid expected answer. Check the four required invoice fields")
	}
	if _, err := extract.InvoiceTask("", "completed invoice answer", answer); err != nil {
		return errors.New("invalid model answer file. Verify you saved the complete four-field JSON reply")
	}
	result := "correct"
	if check.Grade(string(answer)) != nil {
		result = "incorrect"
	}
	if !*send {
		if *asJSON {
			return writeComparisonJSON(w, map[string]any{"result": result, "sent": false})
		}
		_, err = fmt.Fprintf(w, "Local invoice check · %s\nNo outcome sent. Review the source and receipt before using -send.\n", result)
		return err
	}
	// Reuse the report path, including its scoped authorization and no-redirect transport.
	return submitLocalOutcome(ctx, *port, gateway.OutcomeRequest{DecisionID: *decision, TaskID: *task, EvaluatorVersion: *evaluator, Result: result}, *asJSON, w)
}
