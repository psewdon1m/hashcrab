package corpus

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/store"
)

func TestImportAndPrepareWindow(t *testing.T) {
	cfg := testConfig(t)
	out := filepath.Join(t.TempDir(), "release")
	manifest, err := Generate(cfg, out)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := ReadManifest(filepath.Join(out, "corpus-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ManifestHash != manifest.ManifestHash {
		t.Fatal("manifest hash changed")
	}
	s, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := Import(ctx, s.DB, cfg, loaded); err != nil {
		t.Fatal(err)
	}
	if err := Import(ctx, s.DB, cfg, loaded); err != nil {
		t.Fatalf("idempotent import failed: %v", err)
	}
	if err := PrepareWindow(ctx, s.DB, cfg, "baseline-01", "classifier.v1", "aggregate.v1"); err != nil {
		t.Fatal(err)
	}
	var pages, assignments, denominator int
	s.DB.QueryRow("SELECT COUNT(*) FROM pages").Scan(&pages)
	s.DB.QueryRow("SELECT COUNT(*) FROM experiment_assignments").Scan(&assignments)
	s.DB.QueryRow("SELECT COUNT(*) FROM observation_window_pages").Scan(&denominator)
	if pages != 243 || assignments != 216 || denominator != 216 {
		t.Fatalf("pages=%d assignments=%d denominator=%d", pages, assignments, denominator)
	}
}
