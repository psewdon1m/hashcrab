package aggregate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/ingest"
	"github.com/hashcrab/hashcrab/internal/privacy"
	"github.com/hashcrab/hashcrab/internal/store"
)

func TestAggregateVerifiedExternalProviderPages(t *testing.T) {
	cfg, err := config.Load(filepath.Join("..", "..", "config", "lab.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Experiment.PlannedPublishedAt = "2026-08-19T00:00:00Z"
	out := filepath.Join(t.TempDir(), "release")
	manifest, err := corpus.Generate(cfg, out)
	if err != nil {
		t.Fatal(err)
	}
	var page corpus.Page
	for _, p := range manifest.Pages {
		if p.TreatmentID == "machine" {
			page = p
			break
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
	if err = corpus.Import(ctx, s.DB, cfg, manifest); err != nil {
		t.Fatal(err)
	}
	if err = corpus.PrepareWindow(ctx, s.DB, cfg, "baseline-01", classify.Version, Version); err != nil {
		t.Fatal(err)
	}
	if err = classify.SeedRegistry(ctx, s.DB, cfg.Registry); err != nil {
		t.Fatal(err)
	}
	protector, _ := privacy.New(bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), nil, "epoch", "", "fp.v1")
	logPath := filepath.Join(t.TempDir(), "edge.jsonl")
	var raw []byte
	for idx, spec := range []struct{ timestamp, route, origin string }{
		{"2026-08-19T12:00:00Z", "content_html", "external"},
		{"2026-08-20T12:00:00Z", "content_markdown", "external"},
		{"2026-08-20T12:01:00Z", "content_html", "synthetic"},
	} {
		path := page.CanonicalPath
		if spec.route == "content_markdown" {
			path = "/machine/" + page.ID + ".md"
		}
		e := events.RawEdgeEvent{Schema: events.RawSchema, RequestID: fmt.Sprintf("req-%d", idx), Timestamp: spec.timestamp,
			SiteID: page.SiteID, Hostname: hostFor(cfg, page.SiteID), Method: "GET", HTTPVersion: "HTTP/2.0", Path: path,
			RouteClass: spec.route, Representation: map[string]string{"content_html": "html", "content_markdown": "markdown"}[spec.route],
			Status: 200, ResponseBytes: 100, LatencyMS: 2, UserAgent: "ExampleSearchBot/1.0", SourceIP: "192.0.2.4",
			TrafficOrigin: spec.origin, OriginReason: "test-edge", OriginPolicyVersion: "origin.v1", PageID: page.ID,
			ExperimentID: cfg.Experiment.ID, TreatmentID: page.TreatmentID, EdgePolicyVersion: "edge.v1", ContentSnapshotVersion: cfg.Experiment.SnapshotVersion}
		data, _ := json.Marshal(e)
		raw = append(raw, data...)
		raw = append(raw, '\n')
	}
	if err = os.WriteFile(logPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ing := &ingest.Ingestor{DB: s.DB, Protector: protector, MaxEventBytes: 65536, PrivateDays: 30, Now: func() time.Time { return time.Date(2026, 8, 20, 13, 0, 0, 0, time.UTC) }}
	if _, err = ing.RunOnce(ctx, logPath); err != nil {
		t.Fatal(err)
	}
	classifier, err := classify.New(s.DB, protector, cfg.Registry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = classifier.RunPending(ctx, 100); err != nil {
		t.Fatal(err)
	}
	result, err := Run(ctx, s.DB, "baseline-01")
	if err != nil {
		t.Fatal(err)
	}
	if result.ProviderPageObservations != 1 {
		t.Fatalf("observations=%d", result.ProviderPageObservations)
	}
	if result.MachineAdoption != 1 {
		t.Fatalf("adoption=%f", result.MachineAdoption)
	}
	if result.RepeatProviderPageRate != 1 {
		t.Fatalf("repeat=%f", result.RepeatProviderPageRate)
	}
	var requests, days int
	s.DB.QueryRow("SELECT request_count,distinct_active_days FROM provider_page_observations WHERE aggregation_run_id=?", result.RunID).Scan(&requests, &days)
	if requests != 2 || days != 2 {
		t.Fatalf("requests=%d days=%d", requests, days)
	}
	repeated, err := Run(ctx, s.DB, "baseline-01")
	if err != nil {
		t.Fatal(err)
	}
	if repeated.RunID != result.RunID {
		t.Fatalf("same input created run %d after %d", repeated.RunID, result.RunID)
	}
	var runCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM aggregation_runs`).Scan(&runCount); err != nil || runCount != 1 {
		t.Fatalf("runCount=%d err=%v", runCount, err)
	}
}

func hostFor(cfg config.Config, siteID string) string {
	for _, s := range cfg.Sites {
		if s.ID == siteID {
			return s.PublicHostname
		}
	}
	return ""
}
