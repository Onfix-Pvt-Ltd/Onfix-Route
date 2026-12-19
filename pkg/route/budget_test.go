package route

import "testing"

func TestChargeBound(t *testing.T) {
	in, out := 0.000001, 1.0
	m := Model{BudgetUSD: 2, InputRate: &in, OutputRate: &out, OutputLimit: 100}
	if v, ok := ChargeBound(m, 1, 20, 3); !ok || v != 60001 {
		t.Fatal("multiple choices and fractional unit", v, ok)
	}
	for _, args := range [][3]int{{0, 1, 1}, {1, 0, 1}, {1, 101, 1}, {1, 1, 129}, {1, 1, 0}} {
		if _, ok := ChargeBound(m, args[0], args[1], args[2]); ok {
			t.Fatal("unbounded estimate", args)
		}
	}
	m.InputRate = nil
	if _, ok := ChargeBound(m, 64, 50, 1); ok {
		t.Fatal("missing price accepted")
	}
}
