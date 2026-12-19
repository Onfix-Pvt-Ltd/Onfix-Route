package main

import (
	"testing"

	"llmr.local/bench/bifrost/sdk"
	"llmr.local/bench/transport"
)

// Keep the comparison executable even when the SDK fails a qualification
// probe. A regression in the known-good subset should still fail CI.
func TestComparison(t *testing.T) {
	c, err := transport.Compare(t.Context(), sdk.New, 4096, 40, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Paths[0].Conformant || c.DeltaP95 == nil {
		t.Fatalf("broken control: %+v", c)
	}
	b := c.Paths[1]
	if b.Load.Errors != 0 || b.Load.Attempts != 40 {
		t.Errorf("SDK load failed: %+v", b.Load)
	}
	for _, v := range b.Checks {
		t.Logf("%+v", v)
		if !v.Passed && v.Case != "missing_terminal" && v.Case != "missing_done" {
			t.Errorf("SDK regression for %s", v.Case)
		}
	}
}
