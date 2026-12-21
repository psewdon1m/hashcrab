package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrateCleanDatabase(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatalf("migration must be idempotent: %v", err)
	}
	if err := s.IntegrityCheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"request_facts", "classification_events", "provider_page_observations", "report_snapshots"} {
		var got string
		if err := s.DB.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&got); err != nil {
			t.Fatalf("missing table %s: %v", table, err)
		}
	}
}

func TestMigrateHistoricalDatabase(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "schema-1.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	initial, err := migrations.ReadFile("migrations/001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{string(initial),
		"INSERT INTO schema_migrations VALUES('001_initial.sql','2026-08-19T00:00:00Z')",
		"INSERT INTO experiments(id,protocol_version,seed_version,publication_batch,status,created_at) VALUES('e','p','s','b','PREPARED','2026-08-19T00:00:00Z')",
		"INSERT INTO observation_windows(id,experiment_id,starts_at,ends_at,classifier_version,registry_version,aggregation_version,status) VALUES('w','e','2026-08-19T00:00:00Z','2026-09-16T00:00:00Z','c','r','aggregate.v1','FROZEN')",
		"INSERT INTO report_snapshots VALUES('old','baseline','baseline-report.v1','c','r','aggregate.v1','w','2026-09-16T00:00:00Z','{" + `"history":true` + "}','old-hash')",
	} {
		if _, err = s.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
	var payload, version string
	if err = s.DB.QueryRowContext(ctx, "SELECT payload_json,aggregation_version FROM report_snapshots WHERE id='old'").Scan(&payload, &version); err != nil {
		t.Fatal(err)
	}
	if payload != `{"history":true}` || version != "aggregate.v1" {
		t.Fatalf("historical report changed: %s %s", payload, version)
	}
}

func TestMigrateBackfillsActiveRunWithoutChangingFrozenHistory(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "schema-2.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, version := range []string{"001_initial.sql", "002_observation.sql"} {
		source, err := migrations.ReadFile("migrations/" + version)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.ExecContext(ctx, string(source)); err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.ExecContext(ctx, "INSERT INTO schema_migrations VALUES(?,?)", version, "2026-09-01T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO experiments(id,protocol_version,seed_version,publication_batch,status,created_at) VALUES('exp','protocol','seed','batch','PREPARED','2026-09-01T00:00:00Z')`,
		`INSERT INTO observation_windows(id,experiment_id,starts_at,ends_at,classifier_version,registry_version,aggregation_version,status)
			VALUES('w','exp','2026-09-01T00:00:00Z','2026-09-29T00:00:00Z','c','r','aggregate.v2','FROZEN')`,
		`INSERT INTO aggregation_runs(id,aggregation_type,window_id,window_start,window_end,classifier_version,registry_version,input_watermark,started_at,completed_at,status,version)
			VALUES(1,'provider_page','w','2026-09-01T00:00:00Z','2026-09-29T00:00:00Z','c','r','first','now','now','COMPLETED','aggregate.v2'),
			(2,'provider_page','w','2026-09-01T00:00:00Z','2026-09-29T00:00:00Z','c','r','later','now','now','COMPLETED','aggregate.v2')`,
		`INSERT INTO observation_results VALUES(1,'{}'),(2,'{}')`,
		`UPDATE observation_windows SET frozen_run_id=1 WHERE id='w'`,
	} {
		if _, err = s.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var active, frozen int
	if err = s.DB.QueryRowContext(ctx, "SELECT active_run_id,frozen_run_id FROM observation_windows WHERE id='w'").Scan(&active, &frozen); err != nil {
		t.Fatal(err)
	}
	if active != 2 || frozen != 1 {
		t.Fatalf("active=%d frozen=%d", active, frozen)
	}
}

func TestMigrateDuplicateLedgerPreservesLegacyReconciliation(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "schema-3.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, version := range []string{"001_initial.sql", "002_observation.sql", "003_observation_review.sql"} {
		source, err := migrations.ReadFile("migrations/" + version)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.ExecContext(ctx, string(source)); err != nil {
			t.Fatal(err)
		}
		if _, err = s.DB.ExecContext(ctx, "INSERT INTO schema_migrations VALUES(?,?)", version, "2026-09-01T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`INSERT INTO ingestion_files(id,device_id,inode,generation,path,first_seen_at,lines_seen,events_inserted,duplicates_seen,eof_seen)
		VALUES(1,'fixture','fixture',1,'synthetic.jsonl','2026-09-01T00:00:00Z',3,2,1,1)`,
		`INSERT INTO ingestion_reconciliations(ingestion_file_id,generation,lines_seen,events_inserted,duplicates_seen,dead_lettered,collisions_seen,last_checked_at,status)
		VALUES(1,1,3,2,1,0,0,'2026-09-01T00:01:00Z','OK')`,
	} {
		if _, err = s.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err = s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
	var lines, inserted, duplicates, attributed int
	if err = s.DB.QueryRowContext(ctx, `SELECT lines_seen,events_inserted,duplicates_seen,(SELECT COUNT(*) FROM ingestion_duplicates)
		FROM ingestion_reconciliations WHERE ingestion_file_id=1`).Scan(&lines, &inserted, &duplicates, &attributed); err != nil {
		t.Fatal(err)
	}
	if lines != 3 || inserted != 2 || duplicates != 1 || attributed != 0 {
		t.Fatalf("legacy reconciliation changed: lines=%d inserted=%d duplicates=%d attributed=%d", lines, inserted, duplicates, attributed)
	}
}
