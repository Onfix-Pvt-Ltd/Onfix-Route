package code

import (
	"fmt"
	"strings"
	"testing"
)

func TestTaskExamplesAndWrongAnswers(t *testing.T) {
	tasks := Tasks()
	if len(tasks) != 12 {
		t.Fatalf("got %d tasks, want 12", len(tasks))
	}
	for i, task := range tasks {
		t.Run(task.ID, func(t *testing.T) {
			wantID := fmt.Sprintf("code-%02d", i+1)
			if task.ID != wantID || task.Family != "code" {
				t.Fatalf("unexpected task metadata: %s/%s", task.Family, task.ID)
			}
			if err := task.Grade(task.Example); err != nil {
				t.Fatalf("correct example failed: %v", err)
			}
			if err := task.Grade(task.Wrong); err == nil {
				t.Fatal("buggy expression passed")
			}
			if len(task.Messages) != 2 || task.Messages[1].Role != "user" {
				t.Fatal("expected system and user messages")
			}
			if strings.Contains(task.Messages[1].Content, "return "+definitions[i].fix+"\n") {
				t.Fatal("fixed source leaked into the prompt")
			}
		})
	}
}

func TestEquivalentExpressions(t *testing.T) {
	// These are structurally different from the stored examples and should
	// pass the hidden tests. Grading cannot depend on string similarity.
	alternatives := []string{
		"threshold <= total",
		"size * page - size",
		"!(now < start || now >= end)",
		"amount >= 0 && used + amount <= limit",
		"(size - 1 + items) / size",
		"(price * 100 - discount * price) / 100",
		"!(aEnd <= bStart || bEnd <= aStart)",
		"now >= created + ttl",
		"attempt < max && (status == 429 || 499 < status && status < 600)",
		"100 * part / total",
		"0 <= row && height > row && 0 <= col && width > col",
		"timestamp + width - (timestamp % width + width) % width - width",
	}
	tasks := Tasks()
	for i, alternative := range alternatives {
		t.Run(tasks[i].ID, func(t *testing.T) {
			if err := tasks[i].Grade(response(alternative)); err != nil {
				t.Fatalf("equivalent expression failed: %v", err)
			}
		})
	}
}

func TestRejectHostileAndMalformedAnswers(t *testing.T) {
	grade := Tasks()[0].Grade
	cases := []struct {
		name  string
		reply string
	}{
		{"missing object", `"total >= threshold"`},
		{"missing replacement", `{}`},
		{"duplicate field", `{"replacement":"total >= threshold","replacement":"false"}`},
		{"unexpected field", `{"replacement":"total >= threshold","explanation":"x"}`},
		{"trailing object", `{"replacement":"total >= threshold"}{}`},
		{"non-string", `{"replacement":true}`},
		{"null", `{"replacement":null}`},
		{"empty", response(" ")},
		{"too large", response(strings.Repeat(" ", maxReplyBytes) + "total >= threshold")},
		{"too many nodes", response(strings.Repeat("!(", maxExprNodes) + "true" + strings.Repeat(")", maxExprNodes))},
		{"call", response(`true || panic("private-marker")`)},
		{"assignment", response("total = threshold")},
		{"extra statement", response("total >= threshold; return true")},
		{"source injection", response("total >= threshold\n}\nfunc injected() bool { return true")},
		{"selector", response("os.Exit == nil")},
		{"immediately invoked function", response("func() bool { return true }()")},
		{"index", response("[]bool{true}[0]")},
		{"float", response("total >= 1.0")},
		{"large integer", response("total >= 1000000001")},
		{"unsupported operator", response("total << 1 >= threshold")},
		{"unknown variable", response("privateMarker >= total")},
		{"incorrect return type", response("total")},
		{"constant division by zero", response("true && total/0 >= threshold")},
		{"runtime division by zero", response("total/(total-total) >= threshold")},
		{"arithmetic exceeds bound", response("total*1000000000 >= threshold")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := grade(tc.reply)
			if err == nil {
				t.Fatal("invalid replacement passed")
			}
			if strings.Contains(err.Error(), "private-marker") || strings.Contains(err.Error(), "privateMarker") {
				t.Fatal("grader leaked model output in its error")
			}
		})
	}
}

func TestShortCircuitAndWhitespace(t *testing.T) {
	grade := Tasks()[0].Grade
	reply := "   " + response("(total >= threshold) || (false && total/(total-total) > 0)") + "\n"
	if err := grade(reply); err != nil {
		t.Fatalf("valid short-circuit expression failed: %v", err)
	}
}
