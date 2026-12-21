package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/report"
	"github.com/hashcrab/hashcrab/internal/store"
)

func TestImportAndWindowCommitAsOneOperation(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "pinned")
	must(t, err)
	defer l.db.Close()
	before := catalogDigest(t, l.db.DB)

	cfg := l.cfg
	cfg.Experiment.SnapshotVersion += "-other"
	cfg.Registry.Version += "-other"
	cfg.Sites = append(cfg.Sites[:0:0], cfg.Sites...)
	cfg.Sites[0].PublicHostname = "second-content.example"
	cfg.Sites[0].AgentHostname = "agent.second-content.example"
	m, err := corpus.Generate(cfg, filepath.Join(t.TempDir(), "other"))
	must(t, err)

	err = corpus.ImportAndPrepareWindow(ctx, l.db.DB, cfg, m, "pinned", classify.Version, aggregate.Version, classify.SeedRegistryTx)
	if err == nil || !strings.Contains(err.Error(), "immutable observation window mismatch") {
		t.Fatalf("expected window conflict, got %v", err)
	}
	if catalogDigest(t, l.db.DB) != before {
		t.Fatal("conflict changed catalog, registry or window rows")
	}

	must(t, corpus.ImportAndPrepareWindow(ctx, l.db.DB, l.cfg, s.manifest, "pinned", classify.Version, aggregate.Version, classify.SeedRegistryTx))
	if catalogDigest(t, l.db.DB) != before {
		t.Fatal("exact retry changed state")
	}

	// Failure in the last step also rolls back a previously successful snapshot and registry write.
	exec(t, l, `CREATE TRIGGER reject_new_denominator BEFORE INSERT ON observation_window_pages
		WHEN new.window_id='separate' BEGIN SELECT RAISE(ABORT,'fixture denominator failure'); END`)
	err = corpus.ImportAndPrepareWindow(ctx, l.db.DB, cfg, m, "separate", classify.Version, aggregate.Version, classify.SeedRegistryTx)
	if err == nil || !strings.Contains(err.Error(), "fixture denominator failure") {
		t.Fatalf("unexpected denominator error: %v", err)
	}
	if catalogDigest(t, l.db.DB) != before {
		t.Fatal("denominator failure left partial writes")
	}
	exec(t, l, "DROP TRIGGER reject_new_denominator")

	must(t, corpus.ImportAndPrepareWindow(ctx, l.db.DB, cfg, m, "separate", classify.Version, aggregate.Version, classify.SeedRegistryTx))
	original, err := aggregate.ReadWindow(ctx, l.db.DB, "pinned")
	must(t, err)
	second, err := aggregate.ReadWindow(ctx, l.db.DB, "separate")
	must(t, err)
	if original.Snapshot != s.manifest.SnapshotVersion || second.Snapshot != m.SnapshotVersion {
		t.Fatalf("wrong snapshot bindings %s and %s", original.Snapshot, second.Snapshot)
	}
	var snapshots, denominator int
	must(t, l.db.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM content_snapshots),
		(SELECT COUNT(*) FROM observation_window_pages WHERE window_id='separate' AND eligible=1)`).Scan(&snapshots, &denominator))
	if snapshots != 2 || denominator != 216 {
		t.Fatalf("second release snapshots=%d denominator=%d", snapshots, denominator)
	}
}

func catalogDigest(t *testing.T, db *sql.DB) [32]byte {
	t.Helper()
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	for _, table := range []string{"sites", "pages", "experiments", "treatments", "experiment_assignments", "content_snapshots", "content_snapshot_pages",
		"observation_windows", "observation_window_pages", "registry_versions", "providers", "agents", "registry_agents", "provider_registry_sources", "provider_network_ranges"} {
		must(t, encoder.Encode(table))
		rows, err := db.Query("SELECT * FROM " + table + " ORDER BY rowid")
		must(t, err)
		col, err := rows.Columns()
		must(t, err)
		fields := make([]any, len(col))
		args := make([]any, len(fields))
		for i := range fields {
			args[i] = &fields[i]
		}
		for rows.Next() {
			must(t, rows.Scan(args...))
			must(t, encoder.Encode(fields))
		}
		must(t, rows.Err())
		must(t, rows.Close())
	}
	return sha256.Sum256(body.Bytes())
}

func TestIncompleteOrSubstitutedCorpusRejectedBeforeWrites(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "snapshot.sqlite"), 1000)
	must(t, err)
	defer db.Close()
	must(t, db.Migrate(ctx))
	empty := catalogDigest(t, db.DB)
	p := s.pages("site-a", "machine")[0]
	for _, name := range []string{"missing-whole-block", "same-count-substitution", "wrong-publication-time"} {
		t.Run(name, func(t *testing.T) {
			m := s.manifest
			m.Pages = nil
			for _, page := range s.manifest.Pages {
				switch name {
				case "missing-whole-block":
					if page.StratumID == p.StratumID {
						continue
					}
				case "same-count-substitution":
					if page.SiteID == p.SiteID && page.CanonicalPath == "/sources/" {
						page.CanonicalPath = "/unused/"
						page.CanonicalURL = "https://" + s.cfg.Sites[0].PublicHostname + page.CanonicalPath
					}
				case "wrong-publication-time":
					if page.ID == p.ID {
						page.PublishedAt = "2099-01-01T00:00:00Z"
					}
				}
				m.Pages = append(m.Pages, page)
			}
			must(t, rehashManifest(&m))
			if err := corpus.Import(ctx, db.DB, s.cfg, m); err == nil {
				t.Fatal("invalid full-grid contract was accepted")
			}
			if catalogDigest(t, db.DB) != empty {
				t.Fatal("rejected manifest changed the database")
			}
		})
	}
	for range 2 {
		must(t, corpus.ImportAndPrepareWindow(ctx, db.DB, s.cfg, s.manifest, "complete", classify.Version, aggregate.Version, classify.SeedRegistryTx))
	}
	var pages, assignments, eligible int
	must(t, db.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM pages),(SELECT COUNT(*) FROM experiment_assignments),
		(SELECT COUNT(*) FROM observation_window_pages WHERE window_id='complete' AND eligible=1)`).Scan(&pages, &assignments, &eligible))
	if pages != 243 || assignments != 216 || eligible != 216 {
		t.Fatalf("catalog totals: %d/%d/%d", pages, assignments, eligible)
	}
}

func TestReplayOnlyChangesItsOwnWindow(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	for _, tc := range []struct {
		name, duplicated string
		sameExperiment   bool
	}{
		{"A-B-B", "two", false}, {"A-B-A", "one", false}, {"sibling-snapshot", "two", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, err := s.open(ctx, "one")
			must(t, err)
			defer l.db.Close()
			m, cfg := s.manifest, l.cfg
			m.SnapshotVersion = "second-snapshot"
			if !tc.sameExperiment {
				m.ExperimentID = "second-experiment"
			}
			cfg.Experiment.ID, cfg.Experiment.SnapshotVersion = m.ExperimentID, m.SnapshotVersion
			must(t, rehashManifest(&m))
			must(t, corpus.ImportAndPrepareWindow(ctx, l.db.DB, cfg, m, "two", classify.Version, aggregate.Version, nil))
			p := s.pages("site-a", "machine")[0]
			one, two := s.event(1, 0, 1, p, "content_html"), s.event(2, 0, 1, p, "content_html")
			two.ExperimentID, two.ContentSnapshotVersion = m.ExperimentID, m.SnapshotVersion
			base, err := l.ingest(ctx, []events.RawEdgeEvent{one, two})
			must(t, err)
			must(t, l.classify(ctx))
			initial := map[string]aggregate.Result{}
			for _, id := range []string{"one", "two"} {
				r, err := aggregate.Run(ctx, l.db.DB, id)
				must(t, err)
				initial[id] = r
			}
			replay, unchanged := two, "one"
			if tc.duplicated == "one" {
				replay, unchanged = one, "two"
			}
			next, err := l.ingest(ctx, []events.RawEdgeEvent{replay})
			must(t, err)
			if base.FileID != next.FileID || next.Duplicates != 1 || next.Inserted != 0 {
				t.Fatalf("wrong physical replay: %+v", next)
			}
			must(t, aggregate.Seal(ctx, l.db.DB, unchanged, l.now))
			for id, expected := range initial {
				r, err := aggregate.Run(ctx, l.db.DB, id)
				must(t, err)
				rep, err := report.Build(ctx, l.db.DB, id, false)
				must(t, err)
				q := rep.Observation.Quality
				want := 0
				if id == tc.duplicated {
					want = 1
				}
				if q.Lines != 1+want || q.Inserted != 1 || q.Duplicates != want || q.UnattributedDuplicates != 0 || q.Uncertain != 0 || q.Inconsistent != 0 {
					t.Fatalf("%s: wrong replay projection: %+v", id, q)
				}
				if same := r.RunID == expected.RunID && r.InputWatermark == expected.InputWatermark; same != (id == unchanged) {
					t.Fatalf("%s: wrong run selection before=%+v after=%+v", id, expected, r)
				}
			}
			var lines, facts, dups int
			must(t, l.db.DB.QueryRow(`SELECT lines_seen,events_inserted,duplicates_seen FROM ingestion_reconciliations
				WHERE ingestion_file_id=?`, base.FileID).Scan(&lines, &facts, &dups))
			if lines != 3 || facts != 2 || dups != 1 {
				t.Fatalf("physical totals: %d/%d/%d", lines, facts, dups)
			}
		})
	}
}

func TestReplayInSeparateFileAndLegacyCountersRemainVisible(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "scope")
	must(t, err)
	defer l.db.Close()
	e := s.event(1, 0, 1, s.pages("site-a", "machine")[0], "content_html")
	first, err := l.ingest(ctx, []events.RawEdgeEvent{e})
	must(t, err)
	l.log = filepath.Join(t.TempDir(), "replay.log")
	next, err := l.ingest(ctx, []events.RawEdgeEvent{e})
	must(t, err)
	if next.FileID == first.FileID || next.Duplicates != 1 {
		t.Fatal("fixture needs a distinct replay file generation")
	}
	must(t, l.classify(ctx))
	_, err = aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	o, err := report.Build(ctx, l.db.DB, l.window, false)
	must(t, err)
	if q := o.Observation.Quality; q.Files != 2 || q.Lines != 2 || q.Duplicates != 1 {
		t.Fatalf("separate replay source lost: %+v", q)
	}

	// A pre-migration generation has its physical duplicate counter, with
	// no exact row to prove which window the repeat belongs to.
	exec(t, l, `DELETE FROM ingestion_duplicates WHERE ingestion_file_id=?`, next.FileID)
	_, err = aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	legacy, err := report.Build(ctx, l.db.DB, l.window, false)
	must(t, err)
	if q := legacy.Observation.Quality; q.Duplicates != 0 || q.UnattributedDuplicates != 1 || q.Uncertain != 1 || q.Complete() {
		t.Fatalf("legacy replay was treated as attributed or complete: %+v", q)
	}
	// A previously reconciled source with no facts from the current window
	// does not carry its legacy uncertainty into a later observation.
	exec(t, l, `UPDATE ingestion_reconciliations SET last_checked_at=? WHERE ingestion_file_id=?`, l.start.Add(-time.Hour).Format(time.RFC3339Nano), next.FileID)
	_, err = aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	clean, err := report.Build(ctx, l.db.DB, l.window, false)
	must(t, err)
	if q := clean.Observation.Quality; q.Uncertain != 0 || q.UnattributedDuplicates != 0 || q.Lines != 1 {
		t.Fatalf("old unrelated file leaked into window: %+v", q)
	}
	physicalDuplicateCount := 0
	must(t, l.db.DB.QueryRow("SELECT duplicates_seen FROM ingestion_reconciliations WHERE ingestion_file_id=?", next.FileID).Scan(&physicalDuplicateCount))
	if physicalDuplicateCount != 1 {
		t.Fatalf("legacy physical counter lost: %d", physicalDuplicateCount)
	}
}

func TestRegistryRefreshSharesWindowTransaction(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "pinned")
	must(t, err)
	defer l.db.Close()
	feed := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"prefixes":[{"ipv4Prefix":"203.0.113.0/24"}]}`))
	}))
	defer feed.Close()
	cfg := l.cfg
	cfg.Registry.Version += "-updated"
	cfg.Registry.Providers = append(cfg.Registry.Providers[:0:0], cfg.Registry.Providers...)
	provider := &cfg.Registry.Providers[0]
	provider.Sources = []config.RegistrySourceConfig{{URL: feed.URL, AgentID: provider.Agents[0].ID, Format: "prefixes_json"}}
	update, err := classify.FetchRegistry(ctx, cfg.Registry, feed.Client())
	must(t, err)
	before := catalogDigest(t, l.db.DB)
	err = corpus.ImportAndPrepareWindow(ctx, l.db.DB, cfg, s.manifest, "pinned", classify.Version, aggregate.Version, update.SeedAndActivate)
	if err == nil || !strings.Contains(err.Error(), "immutable observation window mismatch") {
		t.Fatalf("expected conflict after refresh, got %v", err)
	}
	if catalogDigest(t, l.db.DB) != before {
		t.Fatal("registry refresh was published on window failure")
	}
	must(t, corpus.ImportAndPrepareWindow(ctx, l.db.DB, cfg, s.manifest, "refreshed", classify.Version, aggregate.Version, update.SeedAndActivate))
	newWindow, err := aggregate.ReadWindow(ctx, l.db.DB, "refreshed")
	must(t, err)
	prior, err := aggregate.ReadWindow(ctx, l.db.DB, "pinned")
	must(t, err)
	active, err := classify.ActiveRegistryVersion(ctx, l.db.DB, cfg.Registry.Version)
	must(t, err)
	if active != newWindow.Registry || !strings.HasPrefix(active, cfg.Registry.Version+"-") || prior.Registry != l.cfg.Registry.Version {
		t.Fatalf("registry activation or window pin failed %q/%q/%q", active, newWindow.Registry, prior.Registry)
	}
}
