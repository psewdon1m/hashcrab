package ops

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
	"github.com/hashcrab/hashcrab/internal/twins"
)

func TestTwinAvailabilityDebounceAndRecovery(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "alerts.sqlite"), 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	probe := twinProbe{side: "v1", code: "mcp", host: "climate-a.example.test", path: "/mcp", status: 405}
	now := time.Date(2027, 1, 15, 7, 0, 0, 0, time.UTC)
	check := func(at time.Time, healthy, immediate bool, want int) {
		t.Helper()
		if err := saveTwinsProbe(ctx, db.DB, probe, at, 0, healthy, immediate); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM alerts WHERE closed_at IS NULL").Scan(&n); err != nil || n != want {
			t.Fatalf("alerts got %d want %d: %v", n, want, err)
		}
	}
	check(now, false, false, 0)
	check(now.Add(59*time.Second), false, false, 0)
	check(now.Add(time.Minute), false, false, 1)
	check(now.Add(2*time.Minute), true, false, 0)
	check(now.Add(3*time.Minute), false, true, 1)
	check(now.Add(4*time.Minute), true, false, 0)
}

func TestTwinMCPMonitorChecksPublishedSchemaAndDisablement(t *testing.T) {
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "release")
	m, err := twins.Generate(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	var host string
	for _, r := range m.Hosts {
		if r.Variant == "v1" {
			host = r.Host
		}
	}
	p := twinProbe{side: "v1", code: "mcp-schema", host: host, path: "/mcp", status: http.StatusOK}
	check := func(settings config.Config) *httptest.ResponseRecorder {
		t.Helper()
		reader, err := twins.Reader(settings, root)
		if err != nil {
			t.Fatal(err)
		}
		req, err := p.request(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		res := httptest.NewRecorder()
		reader.ServeHTTP(res, req)
		return res
	}
	ok := check(cfg)
	if ok.Code != http.StatusOK || !validMCPHealthSchema(ok.Body.Bytes()) {
		t.Fatalf("health monitor rejected the published contract: %d", ok.Code)
	}
	broken := strings.ReplaceAll(ok.Body.String(), `"outputSchema"`, `"otherField"`)
	if broken == ok.Body.String() || validMCPHealthSchema([]byte(broken)) {
		t.Fatal("health monitor accepted a broken tool schema")
	}
	cfg.Twins.MCPEnabled = false
	if off := check(cfg); off.Code != http.StatusNotFound {
		t.Fatalf("disabled MCP returned %d", off.Code)
	}
}

func TestTwinsQueueAlertsOnUncertainLiveDelivery(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "queue-alerts.sqlite"), 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 15, 7, 0, 0, 0, time.UTC)
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "release")
	if _, err = twins.Generate(cfg, root); err != nil {
		t.Fatal(err)
	}
	if err = twins.ImportWindow(ctx, db.DB, cfg, root, "queue"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.DB.ExecContext(ctx, `INSERT INTO twins_index_queue(window_id, mode, event_id, url, revision, kind, state, next_attempt)
	 VALUES('queue', 'dry-run', 'synthetic', 'https://synthetic.example/', 'snapshot', 'update', 'uncertain', '')`); err != nil {
		t.Fatal(err)
	}
	assertAlert := func(at time.Time, want int) {
		t.Helper()
		if err := monitorIndexQueue(ctx, db.DB, at); err != nil {
			t.Fatal(err)
		}
		var open int
		if err := db.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM alerts WHERE code='TWINS_INDEXNOW_QUEUE' AND closed_at IS NULL").Scan(&open); err != nil || open != want {
			t.Fatalf("open queue alerts: %d, want %d: %v", open, want, err)
		}
	}
	assertAlert(now, 0)
	if _, err = db.DB.ExecContext(ctx, "UPDATE twins_index_queue SET mode='live' WHERE event_id='synthetic'"); err != nil {
		t.Fatal(err)
	}
	assertAlert(now.Add(time.Minute), 1)
	if _, err = db.DB.ExecContext(ctx, "UPDATE twins_index_queue SET state='accepted' WHERE event_id='synthetic'"); err != nil {
		t.Fatal(err)
	}
	assertAlert(now.Add(2*time.Minute), 0)
}

func TestTwinsRestoreKeepsReportAndNotificationQueue(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "release")
	if _, err = twins.Generate(cfg, root); err != nil {
		t.Fatal(err)
	}
	source, err := store.Open(filepath.Join(dir, "source.sqlite"), 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err = source.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err = twins.ImportWindow(ctx, source.DB, cfg, root, "fixture"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(202) }))
	defer sink.Close()
	queue, err := twins.IndexNow(ctx, source.DB, "fixture", "dry-run", sink.URL, "local-test-key", true, now)
	if err != nil || queue.States["awaiting_key"] != 81 {
		t.Fatalf("local notifications: %+v %v", queue, err)
	}
	report, err := twins.Measure(ctx, source.DB, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	small := filepath.Join(dir, "limited.zip")
	if _, err = CreateBackupBounded(ctx, source, small, "fixture", now, 128); err == nil {
		t.Fatal("disk cap did not abort backup")
	}
	if _, err = os.Stat(small); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial backup was published")
	}
	backup := filepath.Join(dir, "verified.zip")
	if _, err = CreateBackup(ctx, source, backup, "fixture", now); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "recovered.sqlite")
	if _, err = RestoreBackup(ctx, backup, dest, 2000); err != nil {
		t.Fatal(err)
	}
	recovered, err := store.Open(dest, 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	if err = recovered.IntegrityCheck(ctx); err != nil {
		t.Fatal(err)
	}
	post, err := twins.Measure(ctx, recovered.DB, "fixture")
	if err != nil || post.Hash != report.Hash || len(post.Pairs) != 72 {
		t.Fatalf("restored report changed: %v", err)
	}
	status, err := twins.IndexNow(ctx, recovered.DB, "fixture", "dry-run", sink.URL, "local-test-key", false, now.Add(time.Hour))
	if err != nil || status.Attempted != 0 || status.States["awaiting_key"] != 81 {
		t.Fatalf("restored queue changed: %+v %v", status, err)
	}
}
