package report

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/store"
)

func TestReportRequiresFrozenWindowAndIsIdempotent(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	s.DB.Exec("INSERT INTO experiments(id,protocol_version,seed_version,publication_batch,status,created_at) VALUES('e','p','s','b','PREPARED','2026-01-01T00:00:00Z')")
	s.DB.Exec("INSERT INTO observation_windows(id,experiment_id,starts_at,ends_at,classifier_version,registry_version,aggregation_version,status) VALUES('w','e','2026-01-01T00:00:00Z','2026-01-29T00:00:00Z','c','r','a','PREPARED')")
	s.DB.Exec("INSERT INTO aggregation_runs(aggregation_type,window_id,window_start,window_end,classifier_version,registry_version,input_watermark,started_at,completed_at,status,version) VALUES('provider_page','w','2026-01-01T00:00:00Z','2026-01-29T00:00:00Z','c','r','mark','2026-01-29T00:00:00Z','2026-01-29T00:00:01Z','COMPLETED','a')")
	if _, err = Build(ctx, s.DB, "w", true); err == nil {
		t.Fatal("snapshot must require frozen window")
	}
	if err = FreezeWindow(ctx, s.DB, "w"); err != nil {
		t.Fatal(err)
	}
	a, err := Build(ctx, s.DB, "w", true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Build(ctx, s.DB, "w", true)
	if err != nil {
		t.Fatal(err)
	}
	if a.PayloadHash != b.PayloadHash || a.GeneratedAt != b.GeneratedAt {
		t.Fatal("snapshot is not reproducible")
	}
	var count int
	s.DB.QueryRow("SELECT COUNT(*) FROM report_snapshots").Scan(&count)
	if count != 1 {
		t.Fatalf("snapshots=%d", count)
	}
}
