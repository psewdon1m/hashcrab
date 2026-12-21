package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/aggregate"
	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/control"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/report"
)

func testSuite(t *testing.T) scenarioSuite {
	t.Helper()
	work := t.TempDir()
	cfg, m, _, err := loadRelease(filepath.Join("..", "..", "config", "lab.yaml"), "", work)
	if err != nil {
		t.Fatal(err)
	}
	return scenarioSuite{cfg, m, work}
}

func TestReferenceScenarios(t *testing.T) {
	s := testSuite(t)
	for _, spec := range s.scenarios() {
		t.Run(spec.name, func(t *testing.T) {
			result := s.check(context.Background(), spec)
			if result.Status != "PASS" {
				t.Fatal(result.Error)
			}
		})
	}
}

func TestSiteReachAndHistoricalReport(t *testing.T) {
	ctx := context.Background()
	for _, old := range []bool{false, true} {
		t.Run(fmt.Sprintf("historical=%t", old), func(t *testing.T) {
			s := testSuite(t)
			if old {
				// Construct the original manifest without loading an obsolete deployment file.
				s.cfg.Experiment.ProtocolVersion = "baseline-protocol.v1"
				for i := range s.cfg.Sites {
					host := fmt.Sprintf("site-%d.example", i)
					s.cfg.Sites[i].PublicHostname, s.cfg.Sites[i].AgentHostname = host, "agent."+host
				}
				m, err := corpus.Generate(s.cfg, filepath.Join(s.work, "previous"))
				must(t, err)
				s.manifest = m
			}
			l, err := s.open(ctx, "reach")
			must(t, err)
			defer l.db.Close()
			a := s.pages("site-a", "gateway")[0]
			b := s.pages("site-b", "gateway")[0]
			// Two public representations on A and discovery on both host pairs reach only A.
			_, err = l.ingest(ctx, []events.RawEdgeEvent{
				s.event(1, 0, 1, a, "content_html"), s.event(2, 0, 1, a, "content_json"),
				s.event(3, 0, 1, a, "c4c_manifest"), s.event(4, 0, 1, b, "c4c_manifest"),
			})
			must(t, err)
			must(t, l.classify(ctx))
			_, err = aggregate.Run(ctx, l.db.DB, l.window)
			must(t, err)
			must(t, aggregate.Seal(ctx, l.db.DB, l.window, l.now))
			r, err := report.Build(ctx, l.db.DB, l.window, true)
			must(t, err)
			got, err := report.Build(ctx, l.db.DB, l.window, true)
			must(t, err)
			version, code, key, absent := report.AnalysisVersion, "reached_sites", "machineTrafficSites", "machineTrafficDomains"
			if old {
				version, code, key, absent = "baseline-report.v2", "reached_domains", absent, key
			}
			if got.Schema != version || got.PayloadHash != r.PayloadHash || got.Thresholds[3] != (report.Threshold{Code: code, Actual: 1, Minimum: 2}) {
				t.Fatalf("wrong report version or reach: %s %+v", got.Schema, got.Thresholds)
			}
			raw, err := json.Marshal(got)
			must(t, err)
			if !bytes.Contains(raw, []byte(`"`+key+`":1`)) || bytes.Contains(raw, []byte(absent)) {
				t.Fatalf("unexpected site or domain fields for %s", version)
			}
			got.PayloadHash = ""
			unsigned, err := json.Marshal(got)
			must(t, err)
			if fmt.Sprintf("%x", sha256.Sum256(unsigned)) != r.PayloadHash {
				t.Fatal("snapshot changed when reloaded")
			}
		})
	}
}

func TestObservationCutAndFreeze(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "cut")
	must(t, err)
	defer l.db.Close()
	p := s.pages("site-a", "machine")[0]
	a := s.event(1, 0, 1, p, "content_html")
	a.Timestamp = l.start.Format(time.RFC3339Nano)
	b := s.event(2, 0, 1, p, "content_json")
	b.Timestamp = l.start.Add(28*24*time.Hour - time.Nanosecond).Format(time.RFC3339Nano)
	before := s.event(3, 0, 1, p, "content_html")
	before.Timestamp = l.start.Add(-time.Nanosecond).Format(time.RFC3339Nano)
	after := s.event(4, 0, 1, p, "content_html")
	after.Timestamp = l.start.Add(28 * 24 * time.Hour).Format(time.RFC3339Nano)
	head := s.event(5, 0, 1, p, "content_markdown")
	head.Method, head.ResponseBytes = "HEAD", 0
	post := s.event(6, 0, 1, p, "content_markdown")
	post.Method = "POST"
	empty := s.event(7, 0, 1, p, "content_html")
	empty.ResponseBytes = 0
	partial := s.event(8, 0, 1, p, "content_json")
	partial.Status = 206
	miss := s.event(9, 0, 1, p, "evidence_api")
	miss.Status = 404
	other := s.event(10, 0, 1, p, "content_html")
	other.ExperimentID = "other"
	incompatible := s.event(11, 0, 1, p, "content_markdown")
	incompatible.ContentSnapshotVersion = "another-snapshot"
	duplicateDay := s.event(12, 0, 1, p, "content_html")
	_, err = l.ingest(ctx, []events.RawEdgeEvent{a, b, before, after, head, post, empty, partial, miss, other, incompatible, duplicateDay})
	must(t, err)
	must(t, l.classify(ctx))
	r, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	preview, err := report.Build(ctx, l.db.DB, l.window, false)
	must(t, err)
	if !preview.Preview || preview.Observation.Total.Deliveries != 3 || preview.Observation.Total.Pairs != 1 ||
		preview.Observation.Quality.Inconsistent != 1 || preview.Observation.Total.Returns.Numerator != 1 {
		t.Fatalf("unexpected preview: %+v", preview.Observation)
	}
	var attempts, machineAttempts, reachDays int
	must(t, l.db.DB.QueryRow(`SELECT content_request_count,machine_rep_request_count,distinct_active_days FROM provider_page_observations WHERE aggregation_run_id=?`, r.RunID).Scan(&attempts, &machineAttempts, &reachDays))
	if attempts != 7 || machineAttempts != 4 || reachDays != 2 {
		t.Fatalf("attempts=%d machine=%d days=%d", attempts, machineAttempts, reachDays)
	}

	// Same ingested/classified timestamps still identify a different input.
	_, err = l.ingest(ctx, []events.RawEdgeEvent{s.event(13, 0, 1, p, "content_html")})
	must(t, err)
	if err = aggregate.Seal(ctx, l.db.DB, l.window, l.now); err == nil {
		t.Fatal("stale run was frozen")
	}
	r2, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	if r2.RunID == r.RunID || r2.InputWatermark == r.InputWatermark {
		t.Fatal("same timestamp hid a new fact")
	}
	must(t, l.classify(ctx))
	r3, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	if r3.RunID == r2.RunID || r3.InputWatermark == r2.InputWatermark {
		t.Fatal("same timestamp hid a new classification")
	}
	r4, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	if r3.RunID != r4.RunID {
		t.Fatal("unchanged input produced another run")
	}
	changedCfg := l.cfg
	changedCfg.Registry = testRegistry()
	changedCfg.Registry.Version = "stage01-registry.changed"
	changedCfg.Registry.Providers[0].Agents[0].Purpose = "ai_training"
	must(t, classify.SeedRegistry(ctx, l.db.DB, changedCfg.Registry))
	exec(t, l, `UPDATE registry_versions SET status=CASE WHEN version='stage01-registry.changed' THEN 'ACTIVE' ELSE 'INACTIVE' END`)
	versionTwo, err := classify.New(l.db.DB, l.ingestor.Protector, changedCfg.Registry)
	must(t, err)
	_, err = versionTwo.RunPending(ctx, 100)
	must(t, err)
	r5, err := aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	if r5.RunID != r4.RunID {
		t.Fatal("classification for another registry changed the run")
	}

	changedCfg.Experiment.ID = "experiment-two"
	changedCfg.Experiment.SnapshotVersion = "snapshot-two"
	m2 := s.manifest
	m2.ExperimentID = changedCfg.Experiment.ID
	m2.SnapshotVersion = changedCfg.Experiment.SnapshotVersion
	must(t, rehashManifest(&m2))
	must(t, corpus.Import(ctx, l.db.DB, changedCfg, m2))
	must(t, corpus.PrepareWindow(ctx, l.db.DB, changedCfg, "two", classify.Version, aggregate.Version))
	rOther, err := aggregate.Run(ctx, l.db.DB, "two")
	must(t, err)
	if rOther.RunID == r5.RunID || rOther.ProviderPageObservations != 0 {
		t.Fatalf("leaked observations: %+v", rOther)
	}
	newEvent := s.event(14, 0, 1, p, "content_markdown")
	newEvent.ExperimentID, newEvent.ContentSnapshotVersion = m2.ExperimentID, m2.SnapshotVersion
	_, err = l.ingest(ctx, []events.RawEdgeEvent{newEvent})
	must(t, err)
	_, err = versionTwo.RunPending(ctx, 100)
	must(t, err)
	rOther, err = aggregate.Run(ctx, l.db.DB, "two")
	must(t, err)
	if rOther.ProviderPageObservations != 1 {
		t.Fatalf("missing second window: %+v", rOther)
	}

	// A partial write failure preserves the previous completed run.
	exec(t, l, `CREATE TRIGGER fail_result BEFORE INSERT ON observation_results BEGIN SELECT RAISE(ABORT,'fixture failure'); END`)
	exec(t, l, `INSERT INTO safety_action_events(action_key,action,started_at,ended_at,reason,policy_version,affected_routes_json,affected_classes_json)
		VALUES('outside','limit',?,?,'fixture','v','[]','[]'),('inside','limit',?,NULL,'fixture','v','[]','[]')`,
		l.start.Add(-time.Hour).Format(time.RFC3339Nano), l.start.Format(time.RFC3339Nano), l.start.Add(time.Hour).Format(time.RFC3339Nano))
	if _, err = aggregate.Run(ctx, l.db.DB, l.window); err == nil {
		t.Fatal("failed run reported success")
	}
	w, err := aggregate.ReadWindow(ctx, l.db.DB, l.window)
	must(t, err)
	old, err := aggregate.ReadObservation(ctx, l.db.DB, w)
	must(t, err)
	if old.RunID != r5.RunID {
		t.Fatal("failed run replaced completed observation")
	}
	exec(t, l, `DROP TRIGGER fail_result`)
	exec(t, l, `UPDATE ingestion_reconciliations SET lines_seen=lines_seen+1`)
	_, err = aggregate.Run(ctx, l.db.DB, l.window)
	must(t, err)
	must(t, aggregate.Seal(ctx, l.db.DB, l.window, l.now))
	_, err = l.ingest(ctx, []events.RawEdgeEvent{s.event(15, 0, 1, p, "content_html")})
	must(t, err)
	must(t, l.classify(ctx))
	final, err := report.Build(ctx, l.db.DB, l.window, true)
	must(t, err)
	repeat, err := report.Build(ctx, l.db.DB, l.window, true)
	must(t, err)
	if final.Preview || repeat.PayloadHash != final.PayloadHash || repeat.GeneratedAt != final.GeneratedAt ||
		final.Observation.Total.Deliveries != 4 || len(final.Observation.Safety) != 1 || final.DataCompleteness != "UNCERTAIN" || final.Observation.Quality.Mismatches != 1 {
		t.Fatalf("unexpected final snapshot: %+v", final)
	}
	unsigned := final
	unsigned.PayloadHash = ""
	body, err := json.Marshal(unsigned)
	must(t, err)
	if fmt.Sprintf("%x", sha256.Sum256(body)) != final.PayloadHash {
		t.Fatal("report digest differs")
	}
}

func TestTrafficPaginationPrivacyAndConnections(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "traffic")
	must(t, err)
	defer l.db.Close()
	p := s.pages("site-a", "machine")[0]
	var ev []events.RawEdgeEvent
	for i := 1; i <= 101; i++ {
		e := s.event(i, 0, 1, p, "content_html")
		e.Timestamp = l.start.Add(time.Second).Format(time.RFC3339Nano)
		e.ResponseBytes, e.LatencyMS = int64(i), int64(i)
		e.Path += "?cookie=" + hiddenMarker
		ev = append(ev, e)
	}
	extra := s.event(102, 0, 1, s.pages("site-b", "machine")[0], "content_html")
	extra.Status = 503
	ev = append(ev, extra)
	_, err = l.ingest(ctx, ev)
	must(t, err)
	must(t, l.classify(ctx))
	auth, err := demoAuth(l.db.DB, "fixture-password")
	must(t, err)
	server, err := control.NewServer(l.db.DB, l.cfg, auth)
	must(t, err)
	now := l.now
	server.Now = func() time.Time { return now }
	var stubMode atomic.Int32
	nginx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch stubMode.Load() {
		case 1:
			fmt.Fprintln(w, "malformed")
		case 2:
			<-r.Context().Done()
		default:
			fmt.Fprint(w, demoStub)
		}
	}))
	defer nginx.Close()
	server.Connections, err = control.NewConnectionMonitor(nginx.URL)
	must(t, err)
	h := server.Handler()
	owner, err := session(auth, "Owner", time.Now().Add(time.Hour))
	must(t, err)
	reader, err := session(auth, "ReadOnly", time.Now().Add(time.Hour))
	must(t, err)
	expired, err := session(auth, "Owner", time.Now().Add(-time.Hour))
	must(t, err)

	for _, tc := range []struct {
		path   string
		cookie *http.Cookie
		status int
	}{
		{"/traffic", nil, 303}, {"/api/control/v1/traffic", nil, 401}, {"/api/control/v1/traffic", expired, 401},
		{"/api/control/v1/audit/export", reader, 403}, {"/api/control/v1/audit/export", owner, 200},
		{"/api/control/v1/traffic?window=unknown", owner, 404}, {"/api/control/v1/traffic?window=traffic&range=7hours", owner, 400},
		{"/api/control/v1/traffic?limit=101", owner, 400}, {"/api/control/v1/traffic?from=2026-01-01", owner, 400},
		{"/api/control/v1/reports/baseline?window=unknown", owner, 404},
	} {
		res := get(h, tc.path, tc.cookie)
		if res.Code != tc.status || bytes.Contains(res.Body.Bytes(), []byte(hiddenMarker)) {
			t.Fatalf("%s = %d, want %d", tc.path, res.Code, tc.status)
		}
	}
	export := get(h, "/api/control/v1/audit/export", owner)
	archive, err := zip.NewReader(bytes.NewReader(export.Body.Bytes()), int64(export.Body.Len()))
	must(t, err)
	for _, file := range archive.File {
		reader, err := file.Open()
		must(t, err)
		body, err := io.ReadAll(reader)
		must(t, err)
		must(t, reader.Close())
		if bytes.Contains(body, []byte(hiddenMarker)) || bytes.Contains(body, []byte("192.0.2.11")) {
			t.Fatal("sensitive fixture value in audit archive")
		}
	}
	filter := "?window=traffic&range=window&site=site-a&status=200&agent=p%3Ademosearch"
	var bytesSeen []int64
	for i, want := range []int{50, 50, 1} {
		page, err := decodePage(h, "/api/control/v1/traffic"+filter+fmt.Sprintf("&page=%d", i+1), reader)
		must(t, err)
		if len(page.Traffic.Rows) != want || page.Traffic.Requests != 101 || *page.Traffic.P95 != 96 || page.Traffic.ErrorRate.Numerator != 0 ||
			page.Connections.Active == nil || *page.Connections.Active != 12 || *page.Connections.Reading != 2 || *page.Connections.Writing != 3 || *page.Connections.Waiting != 7 {
			t.Fatalf("unexpected page %+v", page.Traffic)
		}
		for _, row := range page.Traffic.Rows {
			bytesSeen = append(bytesSeen, row.Bytes)
		}
		if i == 0 && (!strings.Contains(page.Next, "site=site-a") || !strings.Contains(page.Next, "agent=p%3Ademosearch")) {
			t.Fatal(page.Next)
		}
	}
	for i, b := range bytesSeen {
		if b != int64(101-i) {
			t.Fatalf("unstable tied timestamp pagination: %v", bytesSeen)
		}
	}
	for _, mode := range []int32{1, 2, 0} {
		stubMode.Store(mode)
		now = now.Add(31 * time.Second)
		page, err := decodePage(h, "/api/control/v1/traffic"+filter, reader)
		must(t, err)
		state := "stale"
		if mode == 0 {
			state = "current"
		}
		if page.Connections.State != state || *page.Connections.Active != 12 || page.Traffic.Requests != 101 {
			t.Fatalf("refresh gave %+v", page.Connections)
		}
	}
	for _, path := range []string{"/traffic", "/api/control/v1/traffic"} {
		body := get(h, path+filter, reader).Body.String()
		for _, v := range []string{hiddenMarker, "192.0.2.11", "?cookie=", "encrypted_source_ip", "endpoint_fingerprint", "DemoSearch\""} {
			if strings.Contains(body, v) {
				t.Fatalf("traffic leaked %q", v)
			}
		}
	}
}

func TestReplayManifestAndImmutableWindow(t *testing.T) {
	ctx := context.Background()
	s := testSuite(t)
	l, err := s.open(ctx, "replay")
	must(t, err)
	defer l.db.Close()
	must(t, corpus.Import(ctx, l.db.DB, l.cfg, s.manifest))
	must(t, corpus.PrepareWindow(ctx, l.db.DB, l.cfg, l.window, classify.Version, aggregate.Version))
	bad := s.manifest
	bad.Pages = slices.Clone(s.manifest.Pages)
	bad.Pages[0].Title = "tampered"
	must(t, rehashManifest(&bad))
	if err := corpus.Import(ctx, l.db.DB, l.cfg, bad); err == nil {
		t.Fatal("accepted altered manifest under the same snapshot")
	}
	changed := l.cfg
	changed.Experiment.PlannedPublishedAt = l.start.Add(time.Hour).Format(time.RFC3339Nano)
	if err := corpus.PrepareWindow(ctx, l.db.DB, changed, l.window, classify.Version, aggregate.Version); err == nil {
		t.Fatal("accepted changed window")
	}
}

func TestEvidenceDirectoryCannotModifyRelease(t *testing.T) {
	root := t.TempDir()
	if err := separateEvidence(root, filepath.Join(root, "new")); err == nil {
		t.Fatal("accepted evidence path below release")
	}
	must(t, separateEvidence(root, filepath.Join(t.TempDir(), "new")))
	if _, err := os.Stat(filepath.Join(root, "new")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func exec(t *testing.T, l *lab, q string, args ...any) {
	t.Helper()
	_, err := l.db.DB.Exec(q, args...)
	must(t, err)
}
