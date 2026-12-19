// Package pilot provides development suites and private invoice comparison
// validation. The bundled cases are synthetic and clustered by construction.
package pilot

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"llmr.local/eval/code"
	"llmr.local/eval/extract"
	"llmr.local/eval/fixture"
)

const maxHoldoutDocument = 2048

// Case is supplied privately by the project running a holdout. Only Document
// is used to build the model input.
type Case struct {
	Group    string          `json:"group"`
	Document string          `json:"document"`
	Answer   json.RawMessage `json:"answer"`
}

func InvoicePrompt(document string) string {
	return extract.InvoicePrompt(document)
}

// MatchesInvoice recognizes the exact prompt used to test private invoices.
// The caller must additionally require a single user message.
func MatchesInvoice(content string) bool {
	document, ok := strings.CutPrefix(content, InvoicePrompt(""))
	return ok && validDocument(document)
}

func validDocument(document string) bool {
	return len(document) <= maxHoldoutDocument && utf8.ValidString(document) &&
		strings.TrimSpace(document) != "" && !strings.ContainsFunc(document, func(r rune) bool {
		return unicode.IsControl(r) && !unicode.IsSpace(r)
	})
}

func screen() []fixture.Task {
	var tasks []fixture.Task
	for _, t := range extract.Tasks() {
		if t.Grade != nil && t.Family == "invoice" {
			tasks = append(tasks, t)
		}
	}
	tasks = append(tasks, code.Tasks()...)
	for _, t := range extract.Tasks() {
		if t.Grade != nil && t.Family == "challenge" {
			tasks = append(tasks, t)
		}
	}
	return tasks
}

// Tasks returns the graded screen, the 300-case development pilot or a private
// invoice study or holdout. Synthetic pilot variants are not independent evidence.
func Tasks(suite string, holdout []Case) ([]fixture.Task, error) {
	var tasks []fixture.Task
	switch suite {
	case "screen":
		tasks = screen()
	case "pilot":
		invoices, err := developmentInvoices()
		if err != nil {
			return nil, err
		}
		tasks = append(append(screen(), invoices...), questions()...)
	case "study", "holdout":
		var err error
		tasks, err = privateTasks(holdout, suite)
		if err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("unknown evaluation suite")
	}
	for i := range tasks {
		tasks[i].ID = fmt.Sprintf("%s-%04d", suite, i+1)
	}
	return tasks, nil
}

// Ignore case and layout changes when comparing documents.
func normalize(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

func privateTasks(cases []Case, suite string) ([]fixture.Task, error) {
	if len(cases) < 1 || len(cases) > 1200 {
		return nil, fmt.Errorf("%s must contain 1 to 1200 cases", suite)
	}
	invoices, err := developmentInvoices()
	if err != nil {
		return nil, err
	}
	bundled := make([]string, 0, len(invoices)+18)
	for _, task := range append(extract.Tasks(), invoices...) {
		for _, msg := range task.Messages {
			if msg.Role == "user" {
				doc, ok := strings.CutPrefix(msg.Content, InvoicePrompt(""))
				if !ok {
					_, doc, ok = strings.Cut(msg.Content, "\n\n")
					if !ok {
						doc = msg.Content
					}
				}
				if normalized := normalize(doc); normalized != "" {
					bundled = append(bundled, normalized)
				}
			}
		}
	}
	groups, documents := map[string]bool{}, map[string]bool{}
	tasks := make([]fixture.Task, 0, len(cases))
	for i, c := range cases {
		group := normalize(c.Group)
		document := normalize(c.Document)
		if !utf8.ValidString(c.Group) || strings.ContainsFunc(c.Group, unicode.IsControl) || group == "" || suite == "holdout" && groups[group] {
			return nil, fmt.Errorf("%s case %d: invalid or repeated independent group", suite, i+1)
		}
		if !validDocument(c.Document) || documents[document] {
			return nil, fmt.Errorf("%s case %d: invalid or duplicate document", suite, i+1)
		}
		for _, public := range bundled {
			if strings.Contains(public, document) || strings.Contains(document, public) {
				return nil, fmt.Errorf("%s case %d: bundled invoice overlap", suite, i+1)
			}
		}
		task, err := extract.InvoiceTask("", c.Document, c.Answer)
		if err != nil {
			return nil, fmt.Errorf("%s case %d: %w", suite, i+1, err)
		}
		groups[group], documents[document] = true, true
		tasks = append(tasks, task)
	}
	return tasks, nil
}
