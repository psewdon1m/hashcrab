package classify

import (
	"bytes"
	"context"
	"net"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/privacy"
	"github.com/hashcrab/hashcrab/internal/store"
)

func registryConfig() config.RegistryConfig {
	return config.RegistryConfig{Version: "reg.v1", Providers: []config.ProviderConfig{{
		ID: "search", Name: "Search", Agents: []config.AgentConfig{{ID: "search:bot", CanonicalName: "SearchBot", Purpose: "classic_search", UserAgentPattern: "(?i)SearchBot"}},
		Networks: []config.NetworkConfig{{CIDR: "192.0.2.0/24", AgentID: "search:bot"}},
	}}}
}

func TestDecisionConfidence(t *testing.T) {
	c, err := New(nil, nil, registryConfig())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ ua, origin, ip, want string }{
		{"SearchBot/1", "external", "192.0.2.5", "VERIFIED_CIDR"},
		{"SearchBot/1", "external", "203.0.113.5", "CLAIMED_ONLY"},
		{"Other", "external", "203.0.113.5", "UNKNOWN"},
		{"SearchBot/1", "synthetic", "192.0.2.5", "INTERNAL"},
	}
	for _, tt := range tests {
		got := c.Decide(tt.ua, tt.origin, net.ParseIP(tt.ip))
		if got.IdentityConfidence != tt.want {
			t.Errorf("%s/%s got %s want %s", tt.ua, tt.ip, got.IdentityConfidence, tt.want)
		}
	}
}

func TestSeedAndRunPending(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	reg := registryConfig()
	if err := SeedRegistry(ctx, s.DB, reg); err != nil {
		t.Fatal(err)
	}
	p, _ := privacy.New(bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), nil, "epoch", "", "fp.v1")
	protected, _ := p.Protect("req-1", net.ParseIP("192.0.2.8"))
	s.DB.Exec(`INSERT INTO ingestion_files(device_id,inode,generation,path,first_seen_at) VALUES('d','i',1,'x','2026-08-19T00:00:00Z')`)
	s.DB.Exec(`INSERT INTO request_facts(request_id,timestamp,ingested_at,site_id,hostname,method,http_version,path_normalized,route_class,representation,status,response_bytes,latency_ms,normalized_user_agent,traffic_origin,origin_reason,origin_policy_version,edge_policy_version,content_snapshot_version,endpoint_fingerprint,fingerprint_version,key_epoch,payload_hash,ingestion_file_id,ending_byte_offset)
		VALUES('req-1','2026-08-19T00:00:00Z','2026-08-19T00:00:01Z','site','host','GET','HTTP/2','/','content_html','html',200,1,1,'SearchBot/1','external','public','origin.v1','edge.v1','snap',?,'fp.v1','epoch','hash',1,1)`, protected.EndpointFingerprint)
	s.DB.Exec(`INSERT INTO request_private(request_id,encrypted_source_ip,encryption_nonce,encryption_key_epoch,endpoint_fingerprint,fingerprint_version,key_epoch,created_at,expires_at)
		VALUES('req-1',?,?,?,?,'fp.v1','epoch','2026-08-19T00:00:01Z','2026-09-19T00:00:01Z')`, protected.Ciphertext, protected.Nonce, protected.EncryptionKeyEpoch, protected.EndpointFingerprint)
	c, err := New(s.DB, p, reg)
	if err != nil {
		t.Fatal(err)
	}
	n, err := c.RunPending(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("classified=%d", n)
	}
	var confidence string
	s.DB.QueryRow("SELECT identity_confidence FROM classification_events WHERE request_id='req-1'").Scan(&confidence)
	if confidence != "VERIFIED_CIDR" {
		t.Fatalf("confidence=%s", confidence)
	}
}

type fakeResolver struct{ forward net.IP }

func (f fakeResolver) LookupAddr(context.Context, string) ([]string, error) {
	return []string{"crawl.search.msn.com."}, nil
}
func (f fakeResolver) LookupIP(context.Context, string, string) ([]net.IP, error) {
	return []net.IP{f.forward}, nil
}

func TestForwardConfirmedDNSDecision(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(filepath.Join(t.TempDir(), "dns.db"), 1000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	reg := config.RegistryConfig{Version: "dns.v1", Providers: []config.ProviderConfig{{ID: "microsoft", Name: "Microsoft", DNSSuffixes: []string{".search.msn.com"}, Agents: []config.AgentConfig{{ID: "microsoft:bingbot", CanonicalName: "bingbot", Purpose: "classic_search", UserAgentPattern: "(?i)bingbot"}}}}}
	if err := SeedRegistry(ctx, s.DB, reg); err != nil {
		t.Fatal(err)
	}
	c, err := New(s.DB, nil, reg)
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP("203.0.113.9")
	c.Resolver = fakeResolver{forward: ip}
	decision, err := c.DecideContext(ctx, "bingbot/2.0", "external", ip, "hmac:test")
	if err != nil {
		t.Fatal(err)
	}
	if decision.IdentityConfidence != "VERIFIED_DNS" || decision.VerificationMethod != "forward_confirmed_reverse_dns" {
		t.Fatalf("decision=%+v", decision)
	}
	c.Resolver = fakeResolver{forward: net.ParseIP("203.0.113.10")}
	cached, err := c.DecideContext(ctx, "bingbot/2.0", "external", ip, "hmac:test")
	if err != nil || cached.IdentityConfidence != "VERIFIED_DNS" {
		t.Fatalf("cache decision=%+v err=%v", cached, err)
	}
}
