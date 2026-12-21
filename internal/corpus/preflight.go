package corpus

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

type PreflightResult struct {
	ManifestHash     string         `json:"manifestHash"`
	ReleaseIndexHash string         `json:"releaseIndexHash"`
	Snapshot         string         `json:"snapshot"`
	Sites            int            `json:"sites"`
	Pages            int            `json:"pages"`
	Articles         int            `json:"articles"`
	Treatments       map[string]int `json:"treatments"`
	Artifacts        int            `json:"artifacts"`
	InboundLinked    int            `json:"inboundLinked"`
	Checks           []string       `json:"checks"`
}

func PreflightRelease(cfg config.Config, root string) (PreflightResult, error) {
	var result PreflightResult
	manifest, err := ReadManifest(filepath.Join(root, "corpus-manifest.json"))
	if err != nil {
		return result, err
	}
	if manifest.ExperimentID != cfg.Experiment.ID || manifest.SnapshotVersion != cfg.Experiment.SnapshotVersion || manifest.LLMSTxtEnabled != cfg.Experiment.LLMSTxtEnabled {
		return result, fmt.Errorf("manifest does not match frozen experiment configuration")
	}
	published, err := time.Parse(time.RFC3339, manifest.PlannedPublishedAt)
	if err != nil || published.Location() != time.UTC {
		return result, fmt.Errorf("manifest publication timestamp is not UTC")
	}
	if len(manifest.Sites) != 3 || len(manifest.Pages) != 243 {
		return result, fmt.Errorf("corpus cardinality is sites=%d pages=%d, want 3 and 243", len(manifest.Sites), len(manifest.Pages))
	}
	for _, configured := range cfg.Sites {
		site, ok := manifestSite(manifest, configured.ID)
		if !ok || site.PublicHostname != configured.PublicHostname || site.AgentHostname != configured.AgentHostname || site.Language != configured.Language || site.TopicType != configured.TopicType {
			return result, fmt.Errorf("manifest site %s does not match deployment configuration", configured.ID)
		}
	}

	result = PreflightResult{ManifestHash: manifest.ManifestHash, Snapshot: manifest.SnapshotVersion, Sites: len(manifest.Sites), Pages: len(manifest.Pages), Treatments: map[string]int{}}
	strata := map[string]map[string]int{}
	inbound := map[string]int{}
	pageByPath := map[string]map[string]string{}
	for _, site := range manifest.Sites {
		pageByPath[site.ID] = map[string]string{}
	}
	for _, page := range manifest.Pages {
		pageByPath[page.SiteID][page.CanonicalPath] = page.ID
	}
	for _, page := range manifest.Pages {
		site, ok := manifestSite(manifest, page.SiteID)
		if !ok {
			return result, fmt.Errorf("page %s references unknown site", page.ID)
		}
		htmlPath := filepath.Join(root, "hosts", site.PublicHostname, filepath.FromSlash(fileForCanonical(page.CanonicalPath)))
		body, err := os.ReadFile(htmlPath)
		if err != nil {
			return result, fmt.Errorf("read canonical %s: %w", page.ID, err)
		}
		if digestBytes(body) != page.CanonicalHash || page.Artifacts["html"] != page.CanonicalHash {
			return result, fmt.Errorf("canonical content hash mismatch for %s", page.ID)
		}
		text := string(body)
		if !strings.Contains(text, `<link rel="canonical" href="`+page.CanonicalURL+`">`) || strings.Count(strings.ToLower(text), "<h1") != 1 || !strings.Contains(strings.ToLower(text), "<main>") || strings.Contains(strings.ToLower(text), "noindex") {
			return result, fmt.Errorf("HTML contract failed for %s", page.ID)
		}
		for path, targetID := range pageByPath[page.SiteID] {
			if targetID != page.ID && strings.Contains(text, `href="`+path+`"`) {
				inbound[targetID]++
			}
		}
		result.Artifacts++
		if page.PageType != "article" {
			continue
		}
		result.Articles++
		result.Treatments[page.TreatmentID]++
		if strata[page.StratumID] == nil {
			strata[page.StratumID] = map[string]int{}
		}
		strata[page.StratumID][page.TreatmentID]++
		for key, relative := range map[string]string{
			"markdown": filepath.ToSlash(filepath.Join("machine", page.ID+".md")),
			"json":     filepath.ToSlash(filepath.Join("machine", page.ID+".json")),
			"evidence": filepath.ToSlash(filepath.Join("api", "evidence", page.ID+".json")),
		} {
			artifactPath := filepath.Join(root, "hosts", site.PublicHostname, filepath.FromSlash(relative))
			data, readErr := os.ReadFile(artifactPath)
			if page.TreatmentID == "base" {
				if readErr == nil || !os.IsNotExist(readErr) || page.Artifacts[key] != "" {
					return result, fmt.Errorf("base page %s exposes %s", page.ID, key)
				}
				continue
			}
			if readErr != nil || digestBytes(data) != page.Artifacts[key] {
				return result, fmt.Errorf("artifact %s failed for %s", key, page.ID)
			}
			result.Artifacts++
		}
	}
	if result.Articles != 216 {
		return result, fmt.Errorf("article count is %d, want 216", result.Articles)
	}
	for _, treatment := range []string{"base", "machine", "gateway"} {
		if result.Treatments[treatment] != 72 {
			return result, fmt.Errorf("treatment %s count is %d, want 72", treatment, result.Treatments[treatment])
		}
	}
	for stratum, counts := range strata {
		for _, treatment := range []string{"base", "machine", "gateway"} {
			if counts[treatment] != 2 {
				return result, fmt.Errorf("stratum %s has %d %s pages, want 2", stratum, counts[treatment], treatment)
			}
		}
	}
	for _, page := range manifest.Pages {
		if page.CanonicalPath != "/" && inbound[page.ID] == 0 {
			return result, fmt.Errorf("page %s has no internal inbound link", page.ID)
		}
		if page.CanonicalPath != "/" {
			result.InboundLinked++
		}
	}
	for _, site := range manifest.Sites {
		if err := preflightSiteSupport(root, site, manifest.LLMSTxtEnabled); err != nil {
			return result, err
		}
		if err := verifyGatewayPages(root, site, manifest.Pages); err != nil {
			return result, err
		}
	}
	snapshotBytes, err := os.ReadFile(filepath.Join(root, "content-snapshot.json"))
	if err != nil {
		return result, err
	}
	manifestBytes, err := os.ReadFile(filepath.Join(root, "corpus-manifest.json"))
	if err != nil || !bytes.Equal(snapshotBytes, manifestBytes) {
		return result, fmt.Errorf("content snapshot does not match corpus manifest")
	}
	maps, err := os.ReadFile(filepath.Join(root, "nginx", "hashcrab-maps.conf"))
	if err != nil || !strings.Contains(string(maps), `map "$host$uri"`) || !strings.Contains(string(maps), "content_markdown") || !strings.Contains(string(maps), "c4c_manifest") {
		return result, fmt.Errorf("generated nginx route maps are incomplete")
	}
	result.Checks = []string{"manifest-hash", "immutable-artifact-hashes", "balanced-randomization", "html-contract", "internal-links", "robots-sitemap-rss", "machine-treatment-boundary", "gateway-off", "nginx-route-map"}
	result.ReleaseIndexHash, err = verifyReleaseIndex(root, manifest.ManifestHash, cfg.Content.EffectiveMode())
	if err != nil {
		return result, err
	}
	result.Checks = append(result.Checks, "release-index")
	if cfg.Content.EffectiveMode() == "editorial" {
		input, err := loadEditorial(cfg)
		if err != nil {
			return result, err
		}
		if err := verifyPublishedEvidence(root, manifest, input); err != nil {
			return result, err
		}
		expected, err := os.MkdirTemp("", "hashcrab-preflight-")
		if err != nil {
			return result, err
		}
		defer os.RemoveAll(expected)
		if _, err = generateRelease(cfg, expected, input); err != nil {
			return result, err
		}
		if err = compareEditorialRelease(root, expected); err != nil {
			return result, err
		}
		if err = verifyEditorialLinks(root, manifest); err != nil {
			return result, err
		}
		result.Checks = append(result.Checks, "editorial-records", "editorial-links")
	}
	sort.Strings(result.Checks)
	return result, nil
}

func verifyGatewayPages(root string, site ManifestSite, pages []Page) error {
	var doc struct {
		Mode               string
		SiteID             string
		CanonicalHost      string
		CapabilityEndpoint string
		EligiblePages      []struct{ PageID, CanonicalURL string }
	}
	path := filepath.Join(root, "hosts", site.AgentHostname, ".well-known", "c4c.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &doc); err != nil || doc.Mode != "OFF" || doc.SiteID != site.ID ||
		doc.CanonicalHost != site.PublicHostname || doc.CapabilityEndpoint != "https://"+site.AgentHostname+"/capabilities.json" {
		return fmt.Errorf("invalid Gateway manifest for %s", site.ID)
	}
	expected := map[string]string{}
	for _, p := range pages {
		if p.SiteID == site.ID && p.TreatmentID == "gateway" {
			expected[p.ID] = p.CanonicalURL
		}
	}
	if len(expected) != 24 || len(doc.EligiblePages) != len(expected) {
		return fmt.Errorf("incorrect Gateway list cardinality for %s", site.ID)
	}
	for _, p := range doc.EligiblePages {
		if u, known := expected[p.PageID]; !known || u != p.CanonicalURL {
			return fmt.Errorf("unexpected Gateway page for %s: %s", site.ID, p.PageID)
		}
		delete(expected, p.PageID)
	}
	return nil
}

func verifyPublishedEvidence(root string, manifest Manifest, input editorialInput) error {
	for _, page := range manifest.Pages {
		a, ok := input.Articles[page.ID]
		if !ok || page.TreatmentID == "base" {
			continue
		}
		site, _ := manifestSite(manifest, page.SiteID)
		hostRoot := filepath.Join(root, "hosts", site.PublicHostname)
		html, err := os.ReadFile(filepath.Join(hostRoot, fileForCanonical(page.CanonicalPath)))
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(filepath.Join(hostRoot, "api", "evidence", page.ID+".json"))
		if err != nil {
			return err
		}
		var evidence struct {
			Schema, ArticleID, CanonicalURL, Revision, ContentHash, InputHash, ReviewMethod string
			Items                                                                           []struct {
				ID, Anchor, Text, Context, CanonicalURL, Revision, ContentHash, AsOf string
				Sources                                                              []publishedSource
			}
		}
		if json.Unmarshal(raw, &evidence) != nil || evidence.Schema != "evidence.v1" || evidence.ArticleID != page.ID ||
			evidence.CanonicalURL != page.CanonicalURL || evidence.ContentHash != a.Review.ContentHash ||
			evidence.InputHash != a.Review.InputHash || evidence.ReviewMethod != a.Review.Method ||
			evidence.Revision != a.Revision || len(evidence.Items) != len(a.Claims) {
			return fmt.Errorf("Evidence document identity or claim count does not match %s", page.ID)
		}
		for i, item := range evidence.Items {
			claim := a.Claims[i]
			if item.Anchor != claim.Anchor || !strings.Contains(string(html), "id=\""+item.Anchor+"\"") {
				return fmt.Errorf("Evidence anchor %q is absent from canonical HTML for %s", item.Anchor, page.ID)
			}
			if item.ID != claim.ID || item.Text != claim.Text || item.Context != claim.Context ||
				item.CanonicalURL != page.CanonicalURL+"#"+claim.Anchor || item.Revision != a.Revision ||
				item.ContentHash != a.Review.ContentHash || item.AsOf != a.Snapshot ||
				!bytes.Equal(stableJSON(item.Sources), stableJSON(publicSources(claim.Inputs, input.Sources))) {
				return fmt.Errorf("Evidence claim content differs for %s", item.ID)
			}
		}
	}
	return nil
}

func preflightSiteSupport(root string, site ManifestSite, llmsEnabled bool) error {
	siteRoot := filepath.Join(root, "hosts", site.PublicHostname)
	required := []string{"robots.txt", "sitemap-index.xml", "sitemaps/content-0001.xml", "feed.xml", "assets/site.css", "assets/cover.svg"}
	for _, rel := range required {
		data, err := os.ReadFile(filepath.Join(siteRoot, filepath.FromSlash(rel)))
		if err != nil || len(data) == 0 {
			return fmt.Errorf("site %s is missing %s", site.ID, rel)
		}
		if strings.HasSuffix(rel, ".xml") {
			var rootNode struct{ XMLName xml.Name }
			if err := xml.Unmarshal(data, &rootNode); err != nil || rootNode.XMLName.Local == "" {
				return fmt.Errorf("site %s has invalid %s", site.ID, rel)
			}
		}
	}
	robots, _ := os.ReadFile(filepath.Join(siteRoot, "robots.txt"))
	if !strings.Contains(string(robots), "User-agent: *") || !strings.Contains(string(robots), "https://"+site.PublicHostname+"/sitemap-index.xml") {
		return fmt.Errorf("site %s robots contract failed", site.ID)
	}
	_, llmsErr := os.Stat(filepath.Join(siteRoot, "llms.txt"))
	if (llmsEnabled && llmsErr != nil) || (!llmsEnabled && !os.IsNotExist(llmsErr)) {
		return fmt.Errorf("site %s llms.txt state does not match frozen factor", site.ID)
	}
	agentRoot := filepath.Join(root, "hosts", site.AgentHostname)
	for _, rel := range []string{".well-known/c4c.json", "capabilities.json"} {
		data, err := os.ReadFile(filepath.Join(agentRoot, filepath.FromSlash(rel)))
		if err != nil || !strings.Contains(string(data), `"mode": "OFF"`) {
			return fmt.Errorf("site %s agent endpoint %s is absent or active", site.ID, rel)
		}
	}
	return nil
}

func manifestSite(manifest Manifest, id string) (ManifestSite, bool) {
	for _, site := range manifest.Sites {
		if site.ID == id {
			return site, true
		}
	}
	return ManifestSite{}, false
}

func digestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
