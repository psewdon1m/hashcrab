package ops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
)

func TestMonitorMarksInternalAndClosesRecoveredAlert(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "monitor.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	healthy := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Hashcrab-Internal-Token") != "token" {
			t.Error("internal token missing")
		}
		if !healthy {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("expected"))
	}))
	defer server.Close()
	endpoint := []MonitorEndpoint{{Name: "test", URL: server.URL, Contains: "expected"}}
	first, err := MonitorEndpoints(ctx, s.DB, server.Client(), "token", endpoint)
	if err != nil || first.Failed != 1 {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	healthy = true
	second, err := MonitorEndpoints(ctx, s.DB, server.Client(), "token", endpoint)
	if err != nil || second.Healthy != 1 {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	var closed string
	if err := s.DB.QueryRow(`SELECT closed_at FROM alerts WHERE id=?`, monitorAlertID(server.URL)).Scan(&closed); err != nil || closed == "" {
		t.Fatalf("closed=%q err=%v", closed, err)
	}
}

func TestMonitorLocalBackupAlertRecovers(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "monitor.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	rawPath := filepath.Join(dir, "edge.jsonl")
	if err := os.WriteFile(rawPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(dir, "backups")
	cfg := config.Config{Paths: config.PathsConfig{RawLog: rawPath, BackupDir: backupDir}}
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	first, err := MonitorLocal(ctx, s.DB, cfg, now)
	if err != nil || first.Failed != 1 || first.Failures[0] != "backup-freshness" {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(backupDir, "recent.zip")
	if err := os.WriteFile(backupPath, []byte("non-empty"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(backupPath, now, now); err != nil {
		t.Fatal(err)
	}
	second, err := MonitorLocal(ctx, s.DB, cfg, now)
	if err != nil || second.Failed != 0 {
		t.Fatalf("second=%+v err=%v", second, err)
	}
	var closed string
	if err := s.DB.QueryRow(`SELECT closed_at FROM alerts WHERE id='health-backup-stale'`).Scan(&closed); err != nil || closed == "" {
		t.Fatalf("closed=%q err=%v", closed, err)
	}
}
