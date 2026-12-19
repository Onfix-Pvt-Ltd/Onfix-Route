package route

import (
	"reflect"
	"testing"
)

func TestPinHasNoFallback(t *testing.T) {
	models := []Model{{ID: "a", Local: true, Verified: true}, {ID: "b", Verified: true}, {ID: "c", Local: true}}
	p := Profile{Pinned: "b", LocalOnly: true}
	d, err := Plan(p, models, "")
	if err != ErrLocal || d.ID != "b" {
		t.Fatal(d, err)
	}
	if _, err = Plan(p, models, "b"); err != ErrLocal {
		t.Fatal("probe bypass")
	}
	p.Pinned = "c"
	if _, err = Plan(p, models, ""); err != ErrVerify {
		t.Fatal(err)
	}
	a, err := Plan(p, models, "c")
	b, _ := Plan(p, models, "c")
	if err != nil || !reflect.DeepEqual(a, b) || len(a.Exclusions) != 2 {
		t.Fatal(a, b, err)
	}
	models[2].NeedsKey = true
	if _, err = Plan(p, models, "c"); err != ErrKey {
		t.Fatal(err)
	}
}
