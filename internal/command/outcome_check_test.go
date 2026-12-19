package command

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"llmr.local/eval/extract"
	"llmr.local/internal/gateway"
)

func TestOutcomesInvoiceCheck(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	task := extract.Tasks()[0]
	ref := file("expected.json", task.Example)
	actual := file("actual.json", task.Example)
	wrong := file("wrong.json", task.Wrong)
	invalid := file("invalid.json", strings.Replace(task.Example, "{", `{"invoice_number":"secret",`, 1))
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		var in gateway.OutcomeRequest
		if r.URL.Path != "/llmr/v1/outcomes" || r.Header.Get("Authorization") != "Bearer scoped-test" || json.Unmarshal(b, &in) != nil || in.Result != "incorrect" || in.TaskID != "ticket" || in.EvaluatorVersion != "invoice-v1" || in.DecisionID != "decision" || strings.Contains(string(b), "invoice_number") || strings.Contains(string(b), ".json") {
			t.Error("unexpected grader submission")
		}
		fmt.Fprint(w, `{"status":"recorded","source":"grader","counted":false,"paused":true}`)
	}))
	defer srv.Close()
	t.Setenv("LLMR_GRADER_KEY", "scoped-test")
	for _, tc := range []struct {
		truth, reply string
		send         bool
		want         string
	}{
		{ref, actual, false, "correct"}, {ref, wrong, false, "incorrect"}, {ref, ref, true, ""}, {invalid, actual, true, ""}, {ref, invalid, true, ""}, {ref, wrong, true, "recorded"},
	} {
		var output bytes.Buffer
		args := []string{"check", "-expected", tc.truth, "-actual", tc.reply, "-port", strings.Split(srv.URL, ":")[2], "-task", "ticket", "-decision", "decision", "-evaluator", "invoice-v1", "-json"}
		if tc.send {
			args = append(args, "-send")
		}
		err := runOutcomes(t.Context(), args, &output)
		if (err != nil) != (tc.want == "") || (tc.want != "" && !strings.Contains(output.String(), `"`+tc.want+`"`)) || strings.Contains(output.String(), "invoice_number") || strings.Contains(output.String(), "scoped-test") {
			t.Fatalf("expected %q, got %v, %s", tc.want, err, output.String())
		}
	}
	if calls.Load() != 1 {
		t.Fatal("a preview or invalid file sent a report")
	}
}
