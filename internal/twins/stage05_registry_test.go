package twins

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/classify"
	"github.com/hashcrab/hashcrab/internal/config"
)

func TestStage05LiveWindowPinsFreshRegistryAndPreservesOldWindow(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for i := range cfg.Sites {
		cfg.Sites[i].PublicHostname += ".org"
		if cfg.Sites[i].AgentHostname != "" {
			cfg.Sites[i].AgentHostname += ".org"
		}
	}
	cfg.Server.PublicBaseURL += ".org"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"prefixes":[{"ipv4Prefix":"198.51.100.0/24"}]}`)
	}))
	defer server.Close()
	for i := range cfg.Registry.Providers {
		for j := range cfg.Registry.Providers[i].Sources {
			cfg.Registry.Providers[i].Sources[j].URL = fmt.Sprintf("%s/%d/%d", server.URL, i, j)
		}
	}
	fetched, err := classify.FetchRegistry(ctx, cfg.Registry, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	staleStart := now.Add(8 * 24 * time.Hour)
	cfg.Experiment.PlannedPublishedAt = staleStart.Format(time.RFC3339)
	oldRoot := filepath.Join(t.TempDir(), "old")
	m, err := Generate(cfg, oldRoot)
	if err != nil {
		t.Fatal(err)
	}
	st := testDB(t, cfg, oldRoot)
	old, err := loadWindow(ctx, st.DB, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err = ImportWindowWithRegistry(ctx, st.DB, cfg, oldRoot, "test", fetched); err != nil {
		t.Fatal(err)
	}
	stale, err := loadWindow(ctx, st.DB, "test")
	if err != nil || stale.Registry == old.Registry {
		t.Fatalf("planned legacy binding was not prepared: %v", err)
	}
	admit := func(id string, m Manifest, start time.Time) string {
		t.Helper()
		hash, err := Admit(ctx, st.DB, id, Admission{Mode: "live", Manifest: m.Hash, Hosts: m.Hosts, CheckedAt: start,
			TLS: true, Intake: true, Isolation: true, Barrier: true}, start)
		if err != nil {
			t.Fatal(err)
		}
		return hash
	}
	if err = OpenWindow(ctx, st.DB, "test", admit("test", m, staleStart), false, staleStart); err == nil || !strings.Contains(err.Error(), "fresh fetched provider registry") {
		t.Fatalf("opening with outdated providers did not fail as expected: %v", err)
	}
	cfg.Experiment.PlannedPublishedAt = now.Format(time.RFC3339)
	cfg.Experiment.SnapshotVersion += "-fresh"
	newRoot := filepath.Join(t.TempDir(), "fresh")
	m, err = Generate(cfg, newRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err = ImportWindowWithRegistry(ctx, st.DB, cfg, newRoot, "fresh", fetched); err != nil {
		t.Fatal(err)
	}
	if err = OpenWindow(ctx, st.DB, "fresh", admit("fresh", m, now), false, now); err != nil {
		t.Fatal(err)
	}
	prior, err := loadWindow(ctx, st.DB, "test")
	if err != nil || prior.Registry != stale.Registry || prior.RegistryHash != stale.RegistryHash || prior.State != "LOCAL_PLANNED" {
		t.Fatalf("prior registry binding changed: %+v, %v", prior, err)
	}
	var recorded int
	if err = st.DB.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE action='twins_registry_prepared' AND target_id='test' AND json_extract(context_json,'$.previousSourceHash')=?`, old.RegistryHash).Scan(&recorded); err != nil || recorded != 1 {
		t.Fatalf("prior registry history was not retained: %v", err)
	}
	if err = ImportWindowWithRegistry(ctx, st.DB, cfg, newRoot, "interleaved", fetched); err == nil {
		t.Fatal("registry activated during an observing window")
	}
}
