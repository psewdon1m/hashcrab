package ops

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/store"
)

func TestBackupRestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "source.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO sites(id,public_hostname,agent_hostname,name,topic_type,language,status,created_at) VALUES('site-1','one.test','agent.one.test','One','reference','en','ACTIVE','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	backupPath := filepath.Join(dir, "backup.zip")
	manifest, err := CreateBackup(ctx, s, backupPath, "test", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.RecordCounts["sites"] != 1 {
		t.Fatalf("site count = %d", manifest.RecordCounts["sites"])
	}
	if _, err := VerifyBackup(backupPath); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restoredPath := filepath.Join(dir, "restored", "hashcrab.db")
	if _, err := RestoreBackup(ctx, backupPath, restoredPath, 1000); err != nil {
		t.Fatal(err)
	}
	r, err := store.Open(restoredPath, 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var name string
	if err := r.DB.QueryRow(`SELECT name FROM sites WHERE id='site-1'`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "One" {
		t.Fatalf("restored name = %q", name)
	}
	if _, err := RestoreBackup(ctx, backupPath, restoredPath, 1000); err == nil {
		t.Fatal("expected create-new restore guard")
	}
}

func TestVerifyBackupRejectsUnexpectedMember(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("../secret")
	_, _ = w.Write([]byte("no"))
	_ = zw.Close()
	_ = f.Close()
	if _, err := VerifyBackup(path); err == nil {
		t.Fatal("expected unsafe member rejection")
	}
}

func TestCreateBackupEnforcesOutputLimit(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "source.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bounded.zip")
	if _, err := CreateBackupBounded(ctx, s, path, "test", time.Now(), 1); err == nil {
		t.Fatal("expected configured output limit rejection")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("rejected backup was published: %v", err)
	}
}
