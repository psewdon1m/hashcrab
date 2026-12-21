package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/twins"
)

func TestTwinsOperationsLogIsOutsideObservationRotations(t *testing.T) {
	dir := t.TempDir()
	active := filepath.ToSlash(filepath.Join(dir, "edge.ndjson"))
	operations := twins.OperationsLogPath(active)
	for _, file := range []string{active, active + ".1", operations, operations + ".1"} {
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	inputs, err := discoverRawLogs(active)
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 2 || filepath.ToSlash(inputs[0]) != active+".1" || filepath.ToSlash(inputs[1]) != active {
		t.Fatalf("unexpected intake files: %v", inputs)
	}
}
