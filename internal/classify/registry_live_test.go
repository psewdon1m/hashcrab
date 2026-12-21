package classify

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
)

func TestLiveOfficialRegistrySources(t *testing.T) {
	if os.Getenv("HASHCRAB_LIVE_REGISTRY") != "1" {
		t.Skip("set HASHCRAB_LIVE_REGISTRY=1 for official network feed test")
	}
	cfg, err := config.Load(filepath.Join("..", "..", "deploy", "config", "lab.production.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(filepath.Join(t.TempDir(), "registry.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := UpdateRegistry(ctx, s.DB, cfg.Registry, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if result.Ranges < 100 || !result.Activated {
		t.Fatalf("result=%+v", result)
	}
}
