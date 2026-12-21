package twins

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestRetryAfterHonorsLongServerDelayAndStopsOnOverflow(t *testing.T) {
	now := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		header  string
		minimum time.Duration
	}{
		{"86401", 86401 * time.Second},
		{now.Add(72 * time.Hour).Format(http.TimeFormat), 72 * time.Hour},
	} {
		state, next := indexTransition(1, 429, tc.header, now)
		if state != "retry" || next.Sub(now) < tc.minimum {
			t.Fatalf("server delay skipped: %s, %s", state, next.Sub(now))
		}
	}
	if state, _ := indexTransition(1, 429, "999999999999999999999", now); state != "uncertain" {
		t.Fatal("unrepresentable server delay scheduled a retry")
	}
}

func TestAdmissionRejectionAndInterruptionSurviveReload(t *testing.T) {
	cfg, root, m := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	w, err := loadWindow(ctx, st.DB, "test")
	if err != nil {
		t.Fatal(err)
	}
	a := Admission{Mode: "local", Manifest: m.Hash, Hosts: m.Hosts, CheckedAt: w.Start.Add(-time.Minute), TLS: true, Intake: true, Isolation: true, Barrier: true}
	wrong := a
	wrong.Barrier = false
	if _, err := Admit(ctx, st.DB, "test", wrong, w.Start); err == nil {
		t.Fatal("an incomplete opening barrier was admitted")
	}
	hash, err := Admit(ctx, st.DB, "test", a, w.Start)
	if err != nil {
		t.Fatal(err)
	}
	if err = OpenWindow(ctx, st.DB, "test", "wrong", true, w.Start); err == nil {
		t.Fatal("unbound approval opened a window")
	}
	if err = OpenWindow(ctx, st.DB, "test", hash, true, w.Start); err != nil {
		t.Fatal(err)
	}
	if err = InvalidateWindow(ctx, st.DB, "test", "asymmetric-opening", w.Start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err = OpenWindow(ctx, st.DB, "test", hash, true, w.Start.Add(2*time.Minute)); err == nil {
		t.Fatal("invalidated window reopened")
	}
	report, err := Measure(ctx, st.DB, "test")
	if err != nil || report.Coverage.Decision != "INVALID" {
		t.Fatalf("interrupted state not preserved: %+v %v", report.Coverage, err)
	}
}

func TestExternalDatesUseTheProviderCalendarAndPreserveD35(t *testing.T) {
	cfg, root, _ := fixture(t)
	st := testDB(t, cfg, root)
	ctx := context.Background()
	w, err := loadWindow(ctx, st.DB, "test")
	if err != nil {
		t.Fatal(err)
	}
	s := ExternalSnapshot{Schema: "twins-external.v1", Source: "google-search", State: "available", Scope: "url", Timezone: "America/Los_Angeles",
		From: "2027-01-14", Until: "2027-02-11", Received: w.End.AddDate(0, 0, 7)}
	bad := s
	bad.From, bad.Until = "2000-01-01", "2000-01-02"
	if _, err = importExternal(ctx, st.DB, w, bad); err == nil {
		t.Fatal("unrelated source dates imported")
	}
	if _, err = importExternal(ctx, st.DB, w, s); err != nil {
		t.Fatal(err)
	}
	snapshots, err := ExternalStatus(ctx, st.DB, w.ID)
	if err != nil || snapshots[s.Source].From != s.From || snapshots[s.Source].Until != s.Until || !snapshots[s.Source].Received.Equal(s.Received) {
		t.Fatalf("late delivery rewrote the period: %+v %v", snapshots, err)
	}
	s.Received = s.Received.AddDate(0, 0, 1)
	if _, err = importExternal(ctx, st.DB, w, s); err == nil {
		t.Fatal("report outside the D35 allowance imported")
	}
}
