package classify

import (
	"context"
	"errors"
	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
	"net"
	"testing"
	"time"
)

func TestReflectionSourceIsBoundAndFresh(t *testing.T) {
	cfg := config.RegistryConfig{Version: "twins-registry.v1", UnambiguousRole: true}
	revised := WithReflection(cfg)
	if len(cfg.Providers) != 0 || len(revised.Providers) != 1 || revised.Providers[0].Sources[0].URL != reflectionSource {
		t.Fatal("seed changed")
	}
	revised.Providers[0].Networks = []config.NetworkConfig{{CIDR: "192.0.2.0/24", AgentID: "reflection:reflectionbot"}}
	c, err := New(nil, nil, revised)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	c.Now = func() time.Time { return now }
	c.reflectionFetched = now
	check := func(ua, ip, want string) {
		t.Helper()
		if got := c.Decide(ua, "external", net.ParseIP(ip)); got.IdentityConfidence != want || got.AutomationClass == "verified_search_bot" {
			t.Fatal(got)
		}
	}
	check("Reflectionbot", "192.0.2.1", "VERIFIED_CIDR")
	check("Reflectionbot", "198.51.100.1", "CLAIMED_ONLY")
	c.reflectionFetched = now.Add(-8 * 24 * time.Hour)
	check("Reflectionbot", "192.0.2.1", "CLAIMED_ONLY")
	c.reflectionFetched = now
	c.networks = append(c.networks, networkRule{ProviderID: "other", Network: c.networks[0].Network})
	check("Reflectionbot", "192.0.2.1", "CLAIMED_ONLY")
	if IsProbe("Go-http-client/1.1", "indexnow_key") {
		t.Fatal("unconfirmed client")
	}
}

func TestClassifierHeartbeat(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(t.TempDir()+"/db", 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	check := func(want string) {
		t.Helper()
		state, _, err := Health(ctx, db.DB, now)
		if err != nil || state != want {
			t.Fatalf("want %s, got %s: %v", want, state, err)
		}
	}
	check("Unknown")
	for i := 0; i < 4; i++ {
		now = now.Add(time.Minute)
		if err = StartRun(ctx, db.DB, now); err != nil {
			t.Fatal(err)
		}
		check("Running")
		if err = FinishRun(ctx, db.DB, now, 0, nil); err != nil {
			t.Fatal(err)
		}
		check("Idle")
	}
	now = now.Add(3 * time.Minute)
	check("Stale")
	if err = StartRun(ctx, db.DB, now); err != nil {
		t.Fatal(err)
	}
	if err = FinishRun(ctx, db.DB, now, 0, errors.New("fixture")); err != nil {
		t.Fatal(err)
	}
	check("Failed")
}
