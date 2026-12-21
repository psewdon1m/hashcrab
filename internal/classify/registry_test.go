package classify

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
)

func TestUpdateRegistryCreatesImmutableSnapshot(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"creationTime":"2026-01-01T00:00:00Z","prefixes":[{"ipv4Prefix":"203.0.113.0/24"},{"ipv6Prefix":"2001:db8::/48"}]}`))
	}))
	defer server.Close()
	client := server.Client()
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // test-only TLS endpoint
	cfg := config.RegistryConfig{Version: "registry.v1", Providers: []config.ProviderConfig{{ID: "p", Name: "Provider", Agents: []config.AgentConfig{{ID: "p:bot", CanonicalName: "Bot", Purpose: "search", UserAgentPattern: "Bot"}}, Sources: []config.RegistrySourceConfig{{URL: server.URL, AgentID: "p:bot", Format: "prefixes_json"}}}}}
	s, err := store.Open(filepath.Join(t.TempDir(), "test.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	result, err := UpdateRegistry(context.Background(), s.DB, cfg, client, true)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Activated || result.Ranges != 2 || result.Version == cfg.Version {
		t.Fatalf("result=%+v", result)
	}
	active, err := ActiveRegistryVersion(context.Background(), s.DB, cfg.Version)
	if err != nil || active != result.Version {
		t.Fatalf("active=%s err=%v", active, err)
	}
	result2, err := UpdateRegistry(context.Background(), s.DB, cfg, client, true)
	if err != nil || result2.Version != result.Version {
		t.Fatalf("second=%+v err=%v", result2, err)
	}
	var versions int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM registry_versions`).Scan(&versions); err != nil || versions != 1 {
		t.Fatalf("versions=%d err=%v", versions, err)
	}
}
