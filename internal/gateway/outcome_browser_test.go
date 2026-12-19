package gateway

import (
	"os"
	"os/exec"
	"testing"
)

func TestOutcomesBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	f := rolloutFixture(t, t.TempDir())
	outcomeCompletion(f, "dec_browser_0", "task-zero")
	one := outcomeCompletion(f, "dec_browser_1", "task-one")
	f.send("/admin/tests/feedback", f.admin, object{"id": one.DecisionID, "correct": true}, 200)
	one.EvaluatorVersion, one.Result = "app-v1", "unhelpful"
	submitOutcome(f, f.store.key, one)
	cmd := exec.CommandContext(t.Context(), "node", "../../tests/e2e/outcomes.cjs")
	cmd.Env = append(os.Environ(), "LLMR_TEST_ORIGIN="+f.base, "LLMR_TEST_LOGIN="+f.admin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
	v := readOutcomes(f)
	if v.Mode != "paused" || v.GrantID != "" || v.Reviewed != 1 || v.Graded != 0 || v.Unhelpful != 1 || !v.Locked {
		t.Fatal("unexpected state after browser grade, correction, and revocation")
	}
}
