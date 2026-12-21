package ops

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
)

func TestSafetyStateMachineAndEvents(t *testing.T) {
	limits := config.LimitsConfig{DiskWarningPercent: 70, DiskLimitedPercent: 80, DiskSafetyPercent: 85, DiskCriticalPercent: 90}
	cases := map[int]string{20: "NORMAL", 70: "WARNING", 82: "LIMITED", 87: "SAFETY", 95: "CRITICAL"}
	for input, want := range cases {
		if got := EvaluateSafety(limits, input).Mode; got != want {
			t.Errorf("%d got %s want %s", input, got, want)
		}
	}
	s, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state.json")
	include := filepath.Join(t.TempDir(), "safety.conf")
	now := time.Date(2026, 8, 19, 0, 0, 0, 0, time.UTC)
	if _, err = ApplySafety(ctx, s.DB, limits, 87, statePath, include, now); err != nil {
		t.Fatal(err)
	}
	if _, err = ApplySafety(ctx, s.DB, limits, 20, statePath, include, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var ended string
	if err = s.DB.QueryRow("SELECT ended_at FROM safety_action_events WHERE action_key='disk-mode-SAFETY'").Scan(&ended); err != nil {
		t.Fatal(err)
	}
	if ended == "" {
		t.Fatal("safety interval not closed")
	}
}
