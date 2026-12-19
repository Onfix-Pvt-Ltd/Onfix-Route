package transport

import (
	"strings"
	"testing"
)

func TestDirect(t *testing.T) {
	c, err := Compare(t.Context(), nil, 4096, 20, 500)
	if err != nil {
		t.Fatal(err)
	}
	p := c.Paths[0]
	if !p.Conformant || len(p.Checks) != 8 || p.Load.Attempts != 20 || c.DeltaP95 != nil {
		t.Fatalf("%+v", p)
	}
	for _, v := range p.Checks {
		if v.WireBytes != 4096 || v.Attempts != 1 {
			t.Error(v)
		}
	}
}
func TestProbeSizes(t *testing.T) {
	for _, name := range cases {
		for _, n := range []int{4096, 128 << 10, 1 << 20} {
			p := newProbe(name, n)
			if len(p.request) != n || strings.Contains(string(p.request), "PAD") {
				t.Fatal(name, n)
			}
		}
	}
}
func TestStats(t *testing.T) {
	if stats([]float64{5, 4, 3, 2, 1}) != (Percentiles{3, 5, 5}) {
		t.Fatal("nearest ranks")
	}
}
