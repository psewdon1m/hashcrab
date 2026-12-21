// Package twins builds and observes the four-site SEO/GEO profile.
package twins

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hashcrab/hashcrab/internal/config"
)

const (
	ManifestFile       = "twins-manifest.json"
	CatalogFile        = "reader/catalog.json"
	ManifestSchema     = "seo-geo-twins.manifest.v1"
	PlanSchema         = "seo-geo-twins.plan.v1"
	PolicyVersion      = "twins-bot-policy.v1"
	CalculationVersion = "twins-coverage.v1"
	MCPVersion         = "2026-07-28"
	ExpectedPlanHash   = "c35ab06f3189860b8ec635d93eb28b08df622cbd27d239ec64019a6f06759311"
)

var canonicalPath = regexp.MustCompile(`^/(?:[a-z0-9-]+/)*$`)
var legacyID = regexp.MustCompile(`^[a-z0-9-]{1,100}$`)

type PlanRow struct {
	SourceID    string `json:"sourceId"`
	Kind        string `json:"pageType"`
	Path        string `json:"path"`
	V0ID        string `json:"v0PageId"`
	V1ID        string `json:"v1PageId"`
	PairID      string `json:"pairId,omitempty"`
	Hub         string `json:"hubId,omitempty"`
	Tier        string `json:"tier,omitempty"`
	Revision    string `json:"revision,omitempty"`
	RecordHash  string `json:"recordSha256,omitempty"`
	ArticleHash string `json:"localArticleSha256,omitempty"`
	Passages    int    `json:"passages,omitempty"`
}

type Plan struct {
	Schema             string `json:"schema"`
	Status             string `json:"status"`
	Seed               string `json:"seed"`
	SourceManifestHash string `json:"sourceManifestHash"`
	FixturePublishedAt string `json:"fixturePublishedAt"`
	Variants           map[string]struct {
		SiteID  string `json:"siteId"`
		Label   string `json:"label"`
		Package string `json:"package"`
	} `json:"variants"`
	Pairs   []PlanRow `json:"pairs"`
	Support []PlanRow `json:"support"`
}

type Page struct {
	ID          string            `json:"pageId"`
	SiteID      string            `json:"siteId"`
	SourceID    string            `json:"sourceId"`
	PairID      string            `json:"pairId,omitempty"`
	Variant     string            `json:"variant,omitempty"`
	Kind        string            `json:"kind"`
	Group       string            `json:"group,omitempty"`
	Hub         string            `json:"hubId,omitempty"`
	Host        string            `json:"host"`
	Path        string            `json:"path"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Revision    string            `json:"revision,omitempty"`
	RecordHash  string            `json:"recordSha256,omitempty"`
	BodyHash    string            `json:"bodySha256"`
	ArticleHash string            `json:"articleSha256,omitempty"`
	Files       map[string]string `json:"formats"`
}

func (p Page) URL() string { return "https://" + p.Host + p.Path }

type Route struct {
	Host      string `json:"host"`
	Path      string `json:"path"`
	File      string `json:"file"`
	Site      string `json:"siteId"`
	Page      string `json:"pageId,omitempty"`
	Group     string `json:"group,omitempty"`
	Class     string `json:"routeClass"`
	Format    string `json:"representation"`
	Canonical string `json:"canonical,omitempty"`
	Size      int    `json:"size,omitempty"`
}

type Manifest struct {
	Schema             string                    `json:"schema"`
	Profile            string                    `json:"profile"`
	Experiment         string                    `json:"experimentId"`
	Snapshot           string                    `json:"snapshotVersion"`
	Protocol           string                    `json:"protocolVersion"`
	Policy             string                    `json:"policyVersion"`
	Calculation        string                    `json:"calculationVersion"`
	Published          string                    `json:"publishedAt"`
	SourceManifestHash string                    `json:"sourceManifestHash"`
	PlanHash           string                    `json:"planSha256"`
	Hosts              []config.HostRole         `json:"hosts"`
	Pairs              []PlanRow                 `json:"pairs"`
	Support            []PlanRow                 `json:"support"`
	Pages              []Page                    `json:"pages"`
	Routes             []Route                   `json:"routes"`
	LegacyRoutes       []config.TwinsLegacyRoute `json:"legacyRoutes,omitempty"`
	Files              map[string]string         `json:"files"`
	Hash               string                    `json:"manifestHash"`
}

type Reference struct {
	ID        string          `json:"sourceId"`
	Locator   string          `json:"locator"`
	URL       string          `json:"url"`
	Publisher string          `json:"publisher"`
	Version   string          `json:"version"`
	FactsHash string          `json:"factsHash"`
	Values    json.RawMessage `json:"values"`
}
type Fragment struct {
	ID          string      `json:"id"`
	PageID      string      `json:"pageId"`
	SourceID    string      `json:"sourceId"`
	Revision    string      `json:"revision"`
	Language    string      `json:"language"`
	AsOf        string      `json:"asOf"`
	Published   string      `json:"publishedAt"`
	Text        string      `json:"text"`
	Context     string      `json:"context"`
	Anchor      string      `json:"anchor"`
	URL         string      `json:"url"`
	RecordHash  string      `json:"recordSha256"`
	ContentHash string      `json:"contentHash"`
	InputHash   string      `json:"inputHash"`
	Method      string      `json:"reviewMethod"`
	References  []Reference `json:"sources"`
}
type Publication struct {
	ID         string   `json:"id"`
	SourceID   string   `json:"sourceId"`
	Hub        string   `json:"hubId"`
	Title      string   `json:"title"`
	Question   string   `json:"question"`
	Answer     string   `json:"answer"`
	URL        string   `json:"url"`
	Revision   string   `json:"revision"`
	Language   string   `json:"language"`
	Author     string   `json:"author"`
	Published  string   `json:"publishedAt"`
	AsOf       string   `json:"asOf"`
	RecordHash string   `json:"recordSha256"`
	Fragments  []string `json:"fragments"`
}
type Catalog struct {
	Schema       string        `json:"schema"`
	Snapshot     string        `json:"snapshot"`
	Host         string        `json:"host"`
	SiteName     string        `json:"siteName"`
	Publisher    string        `json:"publisher"`
	Publications []Publication `json:"publications"`
	Fragments    []Fragment    `json:"fragments"`
}

func Digest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

func canonicalJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

func readJSON(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return decodeJSON(io.LimitReader(f, 48<<20), v)
}
func decodeJSON(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("expected one JSON document")
	}
	return nil
}

func ReadPlan(file string) (Plan, string, error) {
	var p Plan
	b, err := os.ReadFile(file)
	if err != nil {
		return p, "", err
	}
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	hash := Digest(b)
	if hash != ExpectedPlanHash {
		return p, "", errors.New("control plan differs from its approved SHA-256")
	}
	if err = decodeJSON(bytes.NewReader(b), &p); err != nil {
		return p, "", err
	}
	if p.Schema != PlanSchema || len(p.Pairs) != 72 || len(p.Support) != 9 {
		return p, "", errors.New("invalid control plan")
	}
	return p, hash, nil
}

func sign(m Manifest) (string, error) {
	m.Hash = ""
	b, err := canonicalJSON(m)
	if err != nil {
		return "", err
	}
	return Digest(b), nil
}

func ReadManifest(root string) (Manifest, error) {
	var m Manifest
	if err := readJSON(filepath.Join(root, ManifestFile), &m); err != nil {
		return m, err
	}
	return m, ValidateManifest(m)
}

func ValidateManifest(m Manifest) error {
	hash, err := sign(m)
	if err != nil {
		return err
	}
	if m.Hash != hash || m.Schema != ManifestSchema || m.Profile != config.TwinsProfile || m.Protocol != config.TwinsProfile || m.Calculation != CalculationVersion || m.Policy != PolicyVersion || m.PlanHash != ExpectedPlanHash {
		return errors.New("twins manifest hash or version mismatch")
	}
	if len(m.Pages) != 324 || len(m.Pairs) != 72 || len(m.Support) != 9 || len(m.Hosts) != 7 {
		return errors.New("invalid twins cardinality")
	}
	var articles, formats int
	hubs := map[string]int{}
	byID := map[string]Page{}
	byPath := map[string]map[string]bool{}
	pairs := map[string]bool{}
	for _, p := range m.Pages {
		if _, ok := byID[p.ID]; ok || !canonicalPath.MatchString(p.Path) {
			return fmt.Errorf("invalid page identity %s", p.ID)
		}
		byID[p.ID] = p
		if byPath[p.Host] == nil {
			byPath[p.Host] = map[string]bool{}
		}
		if byPath[p.Host][p.Path] {
			return fmt.Errorf("duplicate page route %s", p.Path)
		}
		byPath[p.Host][p.Path] = true
		if p.Kind == "article" {
			articles++
		}
		formats += len(p.Files) - 1
	}
	legacyPaths, legacyIDs := map[string]bool{}, map[string]bool{}
	for _, r := range m.LegacyRoutes {
		if !strings.HasPrefix(r.PreviousPath, "/articles/") || r.PreviousPath == "/articles/" || !canonicalPath.MatchString(r.PreviousPath) || legacyPaths[r.PreviousPath] {
			return errors.New("invalid previous article path")
		}
		legacyPaths[r.PreviousPath] = true
		if r.PreviousID != "" {
			if legacyIDs[r.PreviousID] || byID[r.PreviousID].ID != "" || !legacyID.MatchString(r.PreviousID) {
				return errors.New("invalid previous article identity")
			}
			legacyIDs[r.PreviousID] = true
		}
		for _, host := range m.Hosts {
			if host.Variant == "" {
				continue
			}
			if byPath[host.Host][r.PreviousPath] || r.TargetPath != "" && (!strings.HasPrefix(r.TargetPath, "/articles/") || !byPath[host.Host][r.TargetPath]) {
				return errors.New("previous path conflicts with the current release")
			}
		}
	}
	for _, row := range append(slices.Clone(m.Pairs), m.Support...) {
		a, okA := byID[row.V1ID]
		b, okB := byID[row.V0ID]
		if !okA || !okB || a.Variant != "v1" || b.Variant != "v0" || a.Host == b.Host || a.SourceID != row.SourceID || b.SourceID != row.SourceID ||
			a.Path != row.Path || b.Path != row.Path || a.PairID != row.PairID || b.PairID != row.PairID || a.Kind != row.Kind || b.Kind != row.Kind ||
			a.BodyHash != b.BodyHash || a.BodyHash == "" || a.ArticleHash != b.ArticleHash || len(b.Files) != 1 {
			return fmt.Errorf("pair mismatch for %s", row.SourceID)
		}
		if row.Kind == "article" {
			if row.PairID == "" || pairs[row.PairID] || a.RecordHash != row.RecordHash || b.RecordHash != row.RecordHash || len(a.Files) != 4 || a.ArticleHash == "" {
				return fmt.Errorf("article pair mismatch for %s", row.SourceID)
			}
			pairs[row.PairID] = true
			hubs[row.Hub]++
		}
	}
	for _, n := range hubs {
		if n != 18 {
			return errors.New("pair hub requires 18 records")
		}
	}
	if len(hubs) != 4 || articles != 288 || formats != 504 {
		return errors.New("wrong article, hub or representation count")
	}
	return nil
}

func inventory(root string) (map[string]string, error) {
	out := map[string]string{}
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("release files must be regular")
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ManifestFile {
			return nil
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		out[rel] = Digest(b)
		return nil
	})
	return out, err
}

func ReadCatalog(root string, m Manifest) (Catalog, error) {
	var c Catalog
	b, err := os.ReadFile(filepath.Join(root, CatalogFile))
	if err != nil {
		return c, err
	}
	if Digest(b) != m.Files[CatalogFile] {
		return c, errors.New("catalog integrity check failed")
	}
	if err = decodeJSON(bytes.NewReader(b), &c); err != nil {
		return c, err
	}
	if c.Schema != "twins-public-catalog.v1" || c.Snapshot != m.Snapshot || len(c.Publications) != 72 || len(c.Fragments) != 270 {
		return c, errors.New("invalid catalog")
	}
	return c, nil
}
func fileForPath(route string) string { return path.Join(strings.TrimPrefix(route, "/"), "index.html") }
