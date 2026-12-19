package pilot

import (
	"encoding/json"
	"strings"
	"testing"

	"llmr.local/eval/extract"
)

func TestDevelopmentSuites(t *testing.T) {
	for suite, expected := range map[string]map[string]int{
		"screen": {"invoice": 12, "code": 12, "challenge": 4},
		"pilot":  {"invoice": 180, "code": 12, "challenge": 4, "question": 104},
	} {
		t.Run(suite, func(t *testing.T) {
			tasks, err := Tasks(suite, nil)
			if err != nil {
				t.Fatal(err)
			}
			again, err := Tasks(suite, nil)
			if err != nil {
				t.Fatal(err)
			}
			count, unique, messages := map[string]int{}, map[string]bool{}, map[string]bool{}
			long := 0
			for i, task := range tasks {
				count[task.Family]++
				if task.ID != again[i].ID || unique[task.ID] {
					t.Fatalf("unstable or duplicate task ID %s", task.ID)
				}
				unique[task.ID] = true
				raw, _ := json.Marshal(task.Messages)
				other, _ := json.Marshal(again[i].Messages)
				if string(raw) != string(other) || messages[string(raw)] {
					t.Fatalf("%s: unstable or duplicate prompt", task.ID)
				}
				messages[string(raw)] = true
				if task.Grade == nil || task.Grade(task.Example) != nil || task.Grade(task.Wrong) == nil {
					t.Fatalf("%s: invalid controls", task.ID)
				}
				if task.Family == "invoice" && len(task.Messages[0].Content) > 6000 {
					long++
				}
			}
			if len(count) != len(expected) {
				t.Fatalf("unexpected families: %v", count)
			}
			for family, want := range expected {
				if count[family] != want {
					t.Fatalf("%s: got %d cases, want %d", family, count[family], want)
				}
			}
			if suite == "pilot" && long != 28 {
				t.Fatalf("expected 28 long invoices, got %d", long)
			}
		})
	}
}

func privateCase() Case {
	return Case{
		Group:    "private group",
		Document: "A sealed supplier bill\nInvoice AZ-1\nDate 2026-07-01\nAmount due USD 11.00",
		Answer:   json.RawMessage(`{"invoice_number":"AZ-1","invoice_date":"2026-07-01","currency":"USD","total_minor":1100}`),
	}
}

func TestHoldoutValidatesAndKeepsGradingMaterialPrivate(t *testing.T) {
	c := privateCase()
	tasks, err := Tasks("holdout", []Case{c})
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].ID != "holdout-0001" {
		t.Fatal("unexpected tasks")
	}
	task := tasks[0]
	if len(task.Messages) != 1 || task.Messages[0].Role != "user" || task.Messages[0].Content != InvoicePrompt(c.Document) {
		t.Fatal("unexpected prompt")
	}
	if strings.Contains(task.Messages[0].Content, c.Group) || strings.Contains(task.Messages[0].Content, string(c.Answer)) {
		t.Fatal("private grading material in prompt")
	}
	if task.Grade(task.Example) != nil || task.Grade(task.Wrong) == nil {
		t.Fatal("invalid controls")
	}
}

func TestHoldoutInvalidAnswers(t *testing.T) {
	valid := privateCase()
	for name, raw := range map[string]string{
		"extra":       strings.Replace(string(valid.Answer), "}", `,"unexpected":0}`, 1),
		"duplicate":   strings.Replace(string(valid.Answer), "}", `,"total_minor":1100}`, 1),
		"date":        strings.Replace(string(valid.Answer), "2026-07-01", "2026-02-30", 1),
		"date format": strings.Replace(string(valid.Answer), "2026-07-01", "2026-7-1", 1),
		"currency":    strings.Replace(string(valid.Answer), "USD", "ZZZ", 1),
		"number":      strings.Replace(string(valid.Answer), "AZ-1", " ", 1),
		"null":        strings.Replace(string(valid.Answer), "1100", "null", 1),
		"noninteger":  strings.Replace(string(valid.Answer), "1100", "1100.0", 1),
		"string":      strings.Replace(string(valid.Answer), "1100", `"1100"`, 1),
		"missing":     strings.Replace(string(valid.Answer), `,"total_minor":1100`, "", 1),
		"trailing":    string(valid.Answer) + "{}",
	} {
		t.Run(name, func(t *testing.T) {
			c := valid
			c.Answer = json.RawMessage(raw)
			if _, err := Tasks("holdout", []Case{c}); err == nil {
				t.Fatal("accepted invalid answer")
			}
		})
	}
}

func TestHoldoutRejectsInvalidCases(t *testing.T) {
	valid := privateCase()
	duplicateGroup := privateCase()
	duplicateGroup.Group = strings.ToUpper(valid.Group)
	duplicateGroup.Document += " amended"
	duplicateDoc := privateCase()
	duplicateDoc.Group = "another group"
	duplicateDoc.Document = " " + strings.ReplaceAll(strings.ToUpper(valid.Document), "\n", "\t") + " "
	bundled := privateCase()
	bundled.Document, _ = strings.CutPrefix(extract.Tasks()[0].Messages[0].Content, InvoicePrompt(""))
	wrapped := bundled
	wrapped.Document += "\nMore supporting detail."
	pilot, err := Tasks("pilot", nil)
	if err != nil {
		t.Fatal(err)
	}
	bundledPilot := privateCase()
	bundledPilot.Document, _ = strings.CutPrefix(pilot[28].Messages[0].Content, InvoicePrompt(""))
	for name, cases := range map[string][]Case{
		"empty":           {},
		"exceeds limit":   make([]Case, 1201),
		"missing group":   {{Document: valid.Document, Answer: valid.Answer}},
		"missing doc":     {{Group: valid.Group, Answer: valid.Answer}},
		"long doc":        {{Group: valid.Group, Document: strings.Repeat("é", 1025), Answer: valid.Answer}},
		"duplicate group": {valid, duplicateGroup},
		"duplicate doc":   {valid, duplicateDoc},
		"bundled doc":     {bundled},
		"wrapped doc":     {wrapped},
		"bundled pilot":   {bundledPilot},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Tasks("holdout", cases); err == nil {
				t.Fatal("accepted invalid cases")
			}
		})
	}
}

func TestMatchesInvoice(t *testing.T) {
	for _, doc := range []string{"supplier invoice", strings.Repeat("é", 1024)} {
		if !MatchesInvoice(InvoicePrompt(doc)) {
			t.Fatal("rejected matching prompt")
		}
	}
	for _, content := range []string{
		"Extract an invoice",
		" " + InvoicePrompt("real invoice"),
		InvoicePrompt(""),
		InvoicePrompt(" \t\n "),
		InvoicePrompt(strings.Repeat("é", 1025)),
		InvoicePrompt(string([]byte{0xff})),
	} {
		if MatchesInvoice(content) {
			t.Fatal("accepted invalid prompt")
		}
	}
}
