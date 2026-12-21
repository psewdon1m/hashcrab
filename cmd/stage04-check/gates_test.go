package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAcceptanceVerdictCanPassAndRejectsMissingEvidence(t *testing.T) {
	for _, missing := range []bool{false, true} {
		root := t.TempDir()
		g := newVerdict(root)
		for n := 1; n <= 16; n++ {
			id := fmt.Sprintf("S%02d", n)
			name := id + ".json"
			if !missing || id != "S11" {
				if err := os.WriteFile(filepath.Join(root, name), []byte("{}\n"), 0640); err != nil {
					t.Fatal(err)
				}
			}
			g.pass(id, "isolated verdict fixture", name)
		}
		err := g.finish(nil)
		if missing {
			if err == nil || g.status["S11"].Status != "FAIL" || g.status["S17"].Status == "PASS" {
				t.Fatalf("missing artifact accepted: %v %+v", err, g.status)
			}
		} else if err != nil || g.status["S17"].Status != "PASS" {
			t.Fatalf("complete positive verdict failed: %v", err)
		}
	}
}
