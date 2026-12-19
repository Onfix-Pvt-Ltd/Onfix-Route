package extract

import "testing"

func TestZeroAmountStillRequiresAnInteger(t *testing.T) {
	if Tasks()[6].Grade(`{"invoice_number":"PC-3009","invoice_date":"2026-08-12","currency":"AUD","total_minor":null}`) == nil {
		t.Fatal("null is not zero")
	}
}

func TestFixtureShapeAndGrades(t *testing.T) {
	tasks := Tasks()
	if len(tasks) != 18 {
		t.Fatalf("got %d tasks, want 18", len(tasks))
	}
	seen := map[string]bool{}
	graded := 0
	for _, task := range tasks {
		if seen[task.ID] {
			t.Fatalf("duplicate task ID %q", task.ID)
		}
		seen[task.ID] = true
		if task.Family == "recovery" {
			if task.Grade != nil || task.Fault == "" {
				t.Errorf("%s: recovery requires fault and no grader", task.ID)
			}
			continue
		}
		if task.Grade == nil {
			t.Errorf("%s: missing grader", task.ID)
			continue
		}
		graded++
		if err := task.Grade(task.Example); err != nil {
			t.Errorf("%s: example rejected: %v", task.ID, err)
		}
		if err := task.Grade(task.Wrong); err == nil {
			t.Errorf("%s: wrong control passed", task.ID)
		}
	}
	if graded != 16 {
		t.Errorf("got %d graded tasks, want 16", graded)
	}
}

func TestGradeRejectsDuplicateUnknownMissingTrailingAndWrongFields(t *testing.T) {
	grade := Tasks()[0].Grade
	for name, raw := range map[string]string{
		"duplicate":        `{"invoice_number":"NW-1048","invoice_number":"NW-1048","invoice_date":"2026-02-03","currency":"USD","total_minor":12960}`,
		"unknown":          `{"invoice_number":"NW-1048","invoice_date":"2026-02-03","currency":"USD","total_minor":12960,"note":"x"}`,
		"missing":          `{"invoice_number":"NW-1048","invoice_date":"2026-02-03","currency":"USD"}`,
		"trailing value":   `{"invoice_number":"NW-1048","invoice_date":"2026-02-03","currency":"USD","total_minor":12960} {}`,
		"malformed suffix": `{"invoice_number":"NW-1048","invoice_date":"2026-02-03","currency":"USD","total_minor":12960} trailing`,
		"wrong amount":     `{"invoice_number":"NW-1048","invoice_date":"2026-02-03","currency":"USD","total_minor":12961}`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := grade(raw); err == nil {
				t.Fatal("accepted invalid answer")
			}
		})
	}
}
