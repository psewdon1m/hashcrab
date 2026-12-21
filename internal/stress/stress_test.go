package stress

import (
	"context"
	"testing"
)

func TestStressHarness(t *testing.T) {
	result, err := Run(context.Background(), t.TempDir(), 1000, 250)
	if err != nil {
		t.Fatal(err)
	}
	if result.CoreEvents != 1000 || result.Inserted != 1003 || result.Duplicates != 4 || result.DeadLetters != 5 || !result.LockPreservedCursor {
		t.Fatalf("unexpected result %+v", result)
	}
}
