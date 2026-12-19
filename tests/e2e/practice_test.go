package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"llmr.local/internal/gateway"
)

func TestPracticeCLI(t *testing.T) {
	launch(t)
	_, count := pairedModels(t, "screen")
	before := cli(t, "receipts")
	run := func(args ...string) gateway.PracticeState {
		t.Helper()
		args = append(append([]string{"practice"}, args...), "-json")
		var result gateway.PracticeState
		if err := json.Unmarshal([]byte(cli(t, args...)), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	if run().Status != "idle" || run("start").Step != "connect" || run("next").Step != "explain" {
		t.Fatal("could not start and connect")
	}
	for _, choice := range []string{"cedar", "private", "willow"} {
		if run("next", "-choice", choice).Status != "running" {
			t.Fatal("choice did not advance practice", choice)
		}
	}
	if run("next").Status != "complete" {
		t.Fatal("practice did not finish")
	}
	report := cli(t, "practice", "report", "-json")
	var result gateway.PracticeReport
	if err := json.Unmarshal([]byte(report), &result); err != nil || !result.Restored || len(result.Steps) != 5 || strings.Contains(report, "exercise_") {
		t.Fatal("invalid report", err)
	}
	if run("start").Step != "connect" || run("stop").Status != "stopped" {
		t.Fatal("could not restart from the finished receipt and stop")
	}
	if run("clear").Status != "idle" || before != cli(t, "receipts") || count.Load() != 2 {
		t.Fatal("practice affected the real gateway or failed to clear")
	}
}

func TestPracticeBrowser(t *testing.T) {
	if os.Getenv("LLMR_BROWSER_TESTS") != "1" {
		t.Skip("set LLMR_BROWSER_TESTS=1 and install playwright-core")
	}
	_, dir := launch(t)
	cmd := exec.CommandContext(t.Context(), "node", "practice.cjs")
	cmd.Env = append(os.Environ(), "LLMR_CONTROL="+filepath.Join(dir, "control.json"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	t.Log(string(out))
}
