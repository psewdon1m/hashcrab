package corpus

import (
	"reflect"
	"testing"
)

func TestAssignBalancedAndDeterministic(t *testing.T) {
	ids := []string{"p6", "p1", "p4", "p2", "p5", "p3"}
	a, err := Assign("seed", "site/hub/low/batch", ids)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Assign("seed", "site/hub/low/batch", ids)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("assignment is not deterministic")
	}
	counts := map[string]int{}
	for _, item := range a {
		counts[item.TreatmentID]++
	}
	for _, treatment := range []string{"base", "machine", "gateway"} {
		if counts[treatment] != 2 {
			t.Fatalf("%s=%d, want 2", treatment, counts[treatment])
		}
	}
}
