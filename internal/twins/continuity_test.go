package twins

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLiveContinuityAndProbeLoss(t *testing.T) {
	cfg, root, _ := fixture(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		samples  []string
		decision string
		signals  int
	}{
		{"outages", []string{"ok", "failed", "failed", "failed", "ok", "ok", "failed", "failed", "ok"}, "INVALID", 4},
		{"missing", []string{"ok", "unknown", "ok"}, "INSUFFICIENT_DATA", 0},
		{"monitor", []string{"ok", "unknown", "unknown", "ok"}, "INSUFFICIENT_DATA", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testDB(t, cfg, root).DB
			w, err := loadWindow(ctx, db, "test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.Exec("UPDATE twins_windows SET state='OBSERVING' WHERE id='test'"); err != nil {
				t.Fatal(err)
			}
			var sink []string
			for i, state := range tc.samples {
				at := w.Start.Add(time.Duration(i) * time.Minute)
				msg, err := RecordProbe(ctx, db, w.ID, Probe{Side: "host", At: at, State: state, Reason: "test"}, at)
				if err != nil {
					t.Fatal(err)
				}
				if msg != "" {
					sink = append(sink, msg)
				}
			}
			if len(sink) != tc.signals || len(sink) > 0 && !strings.Contains(sink[len(sink)-1], "duration=") {
				t.Fatal(sink)
			}
			if _, err = RecordProbe(ctx, db, w.ID, Probe{Side: "host", At: w.End, State: "failed", Reason: "test"}, w.End); err == nil {
				t.Fatal("excluded end")
			}
			m, err := Measure(ctx, db, w.ID)
			if err != nil || m.Coverage.Decision != tc.decision || len(m.Gaps) == 0 || m.Gaps[0].End == "" {
				t.Fatalf("coverage=%s gaps=%v err=%v", m.Coverage.Decision, m.Gaps, err)
			}
			at := w.Start.Add(2 * time.Hour)
			if _, err = RecordProbe(ctx, db, w.ID, Probe{Side: "external", At: at, State: "ok"}, at); err != nil {
				t.Fatal(err)
			}
			if _, err = RecordProbe(ctx, db, w.ID, Probe{Side: "external", At: at.Add(2 * time.Hour), State: "ok"}, at.Add(2*time.Hour)); err != nil {
				t.Fatal(err)
			}
			m, err = Measure(ctx, db, w.ID)
			if err != nil || len(m.Gaps) > 2 {
				t.Fatalf("sparse external probes %v %v", m.Gaps, err)
			}
		})
	}
}
