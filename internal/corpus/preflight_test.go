package corpus

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPreflightGeneratedRelease(t *testing.T) {
	cfg := testConfig(t)
	root := filepath.Join(t.TempDir(), "release")
	if _, err := Generate(cfg, root); err != nil {
		t.Fatal(err)
	}
	result, err := PreflightRelease(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	if result.Pages != 243 || result.Articles != 216 || result.Artifacts != 675 || result.InboundLinked != 240 {
		t.Fatalf("unexpected preflight result: %+v", result)
	}
}

func TestPreflightDetectsChangedCanonical(t *testing.T) {
	cfg := testConfig(t)
	root := filepath.Join(t.TempDir(), "release")
	manifest, err := Generate(cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	page := manifest.Pages[0]
	site, _ := manifestSite(manifest, page.SiteID)
	path := filepath.Join(root, "hosts", site.PublicHostname, filepath.FromSlash(fileForCanonical(page.CanonicalPath)))
	if err := os.WriteFile(path, []byte("changed"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := PreflightRelease(cfg, root); err == nil {
		t.Fatal("expected immutable hash failure")
	}
}
