package corpus

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/config"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	cfg, err := config.Load(filepath.Join("..", "..", "config", "lab.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestGenerateFullBalancedCorpus(t *testing.T) {
	cfg := testConfig(t)
	out := filepath.Join(t.TempDir(), "release")
	manifest, err := Generate(cfg, out)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Pages) != 243 {
		t.Fatalf("pages=%d, want 243", len(manifest.Pages))
	}
	experimental := 0
	counts := map[string]int{}
	strata := map[string]map[string]int{}
	for _, page := range manifest.Pages {
		if page.PageType != "article" {
			continue
		}
		experimental++
		counts[page.TreatmentID]++
		if strata[page.StratumID] == nil {
			strata[page.StratumID] = map[string]int{}
		}
		strata[page.StratumID][page.TreatmentID]++
		if page.CanonicalHash == "" {
			t.Fatalf("page %s has no hash", page.ID)
		}
	}
	if experimental != 216 {
		t.Fatalf("experimental=%d, want 216", experimental)
	}
	for _, treatment := range []string{"base", "machine", "gateway"} {
		if counts[treatment] != 72 {
			t.Fatalf("%s=%d, want 72", treatment, counts[treatment])
		}
	}
	for stratum, c := range strata {
		for _, treatment := range []string{"base", "machine", "gateway"} {
			if c[treatment] != 2 {
				t.Fatalf("%s %s=%d, want 2", stratum, treatment, c[treatment])
			}
		}
	}
	if _, err := os.Stat(filepath.Join(out, "hosts", cfg.Sites[0].PublicHostname, "llms.txt")); !os.IsNotExist(err) {
		t.Fatal("llms.txt must be absent in baseline")
	}
	var base, machine Page
	for _, p := range manifest.Pages {
		if p.TreatmentID == "base" && base.ID == "" {
			base = p
		}
		if p.TreatmentID == "machine" && machine.ID == "" {
			machine = p
		}
	}
	baseSite, _ := findSite(cfg, base.SiteID)
	if _, err := os.Stat(filepath.Join(out, "hosts", baseSite.PublicHostname, "machine", base.ID+".md")); !os.IsNotExist(err) {
		t.Fatal("base must not expose markdown")
	}
	machineSite, _ := findSite(cfg, machine.SiteID)
	if _, err := os.Stat(filepath.Join(out, "hosts", machineSite.PublicHostname, "machine", machine.ID+".md")); err != nil {
		t.Fatalf("machine markdown missing: %v", err)
	}
}

func TestGenerateRefusesOverwrite(t *testing.T) {
	cfg := testConfig(t)
	out := filepath.Join(t.TempDir(), "release")
	if _, err := Generate(cfg, out); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(cfg, out); err == nil {
		t.Fatal("generator must refuse overwrite")
	}
}
