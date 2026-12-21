package twins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
)

var (
	bodyPattern    = regexp.MustCompile(`(?s)<body>.*?</body>`)
	articlePattern = regexp.MustCompile(`(?s)<article class="article-body">.*?</article>`)
	modelID        = regexp.MustCompile(`^claude-(haiku|sonnet|opus)-(\d+)-(\d+)(?:-|$)`)
)

type build struct {
	root string
	m    Manifest
	c    Catalog
}

func Generate(cfg config.Config, output string) (Manifest, error) {
	if !cfg.IsTwins() {
		return Manifest{}, errors.New("twins profile required")
	}
	if err := cfg.Validate(); err != nil {
		return Manifest{}, err
	}
	if output == "" {
		return Manifest{}, errors.New("new release directory required")
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		return Manifest{}, errors.New("release destination already exists or is inaccessible")
	}
	parent := filepath.Dir(output)
	if err := os.MkdirAll(parent, 0750); err != nil {
		return Manifest{}, err
	}
	stage, err := os.MkdirTemp(parent, ".twins-build-")
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(stage)
	base := filepath.Join(stage, "unique")
	source := cfg.TwinsSource()
	accepted, err := corpus.Generate(source, base)
	if err != nil {
		return Manifest{}, err
	}
	articles, sources, err := corpus.ReadEditorialInputs(source)
	if err != nil {
		return Manifest{}, err
	}
	plan, planHash, err := ReadPlan(cfg.Twins.Plan)
	if err != nil {
		return Manifest{}, err
	}
	if cfg.Experiment.Seed != plan.Seed {
		return Manifest{}, errors.New("experiment seed differs from the approved pair plan")
	}
	rawHashes, err := recordHashes(filepath.Join(cfg.Content.Directory, "records.json"))
	if err != nil {
		return Manifest{}, err
	}
	roles, err := cfg.HostRoles()
	if err != nil {
		return Manifest{}, err
	}
	site := map[string]config.SiteConfig{}
	for _, s := range cfg.Sites {
		site[s.ID] = s
	}
	v1, v0 := site["site-c"], site["site-d"]
	b := build{root: filepath.Join(stage, "release"), m: Manifest{Schema: ManifestSchema, Profile: config.TwinsProfile, Experiment: cfg.Experiment.ID,
		Snapshot: cfg.Experiment.SnapshotVersion, Protocol: cfg.Experiment.ProtocolVersion, Policy: PolicyVersion, Calculation: CalculationVersion,
		Published: cfg.Experiment.PlannedPublishedAt, PlanHash: planHash, SourceManifestHash: plan.SourceManifestHash, Hosts: roles, Pairs: plan.Pairs, Support: plan.Support, LegacyRoutes: cfg.Twins.LegacyRoutes},
		c: Catalog{Schema: "twins-public-catalog.v1", Snapshot: cfg.Experiment.SnapshotVersion, Host: v1.PublicHostname, SiteName: v1.Name, Publisher: v1.Author}}
	bySource := map[string]PlanRow{}
	for _, p := range append(slices.Clone(plan.Pairs), plan.Support...) {
		bySource[p.SourceID] = p
	}
	for _, p := range accepted.Pages {
		s := site[p.SiteID]
		content, err := os.ReadFile(filepath.Join(base, "hosts", s.PublicHostname, fileForPath(p.CanonicalPath)))
		if err != nil {
			return Manifest{}, err
		}
		body := bodyPattern.Find(content)
		if len(body) == 0 {
			return Manifest{}, fmt.Errorf("missing generated body for %s", p.ID)
		}
		a, article := articles[p.ID]
		if s.ID == "site-c" {
			row, ok := bySource[p.ID]
			if !ok || row.Path != p.CanonicalPath || row.Kind != p.PageType {
				return Manifest{}, fmt.Errorf("source route does not match plan for %s", p.ID)
			}
			if article {
				ref := articlePattern.Find(body)
				if row.Passes(a, rawHashes[p.ID]) == false || len(ref) == 0 ||
					(cfg.Experiment.PlannedPublishedAt == plan.FixturePublishedAt && Digest(ref) != row.ArticleHash) {
					return Manifest{}, fmt.Errorf("article differs from the approved plan: %s", p.ID)
				}
			}
			body = neutralBody(p, body)
			full := makePage(p, v1, "v1", row, rawHashes[p.ID], body)
			plain := makePage(p, v0, "v0", row, rawHashes[p.ID], body)
			plain.ID = row.V0ID
			if article {
				full.Description = a.Answer
				a.Description = full.Description
				if err = b.addCatalog(full, a, sources, body); err != nil {
					return Manifest{}, err
				}
			}
			if err = b.publication(full, v1, body, a, article, sources); err != nil {
				return Manifest{}, err
			}
			if err = b.publication(plain, v0, body, a, article, sources); err != nil {
				return Manifest{}, err
			}
			continue
		}
		if article {
			old := a.Title
			a = enhancedRecord(a)
			p.Title, p.Description = a.Title, a.Description
			body = bytes.Replace(body, []byte("<h1>"+html.EscapeString(old)+"</h1>"), []byte("<h1>"+html.EscapeString(a.Title)+"</h1>"), 1)
		}
		if p.CanonicalPath == "/about/" {
			body = addDonorLinks(body, v1, v0, s.ID == "site-b")
		}
		extra := makePage(p, s, "", PlanRow{}, rawHashes[p.ID], body)
		if err = b.publication(extra, s, body, a, article, sources); err != nil {
			return Manifest{}, err
		}
	}
	for _, r := range roles {
		switch r.Role {
		case "public":
			srcHost := r.Host
			if r.Variant == "v0" {
				srcHost = v1.PublicHostname
			}
			for _, name := range []string{"site.css", "cover.svg"} {
				raw, err := os.ReadFile(filepath.Join(base, "hosts", srcHost, "assets", name))
				if err != nil {
					return Manifest{}, err
				}
				format := "css"
				if name == "cover.svg" {
					format = "svg"
				}
				if err = b.add(Route{Host: r.Host, Path: "/assets/" + name, Site: r.SiteID, Class: "asset", Format: format}, raw); err != nil {
					return Manifest{}, err
				}
			}
			if err = b.support(r, site[r.SiteID]); err != nil {
				return Manifest{}, err
			}
		case "agent":
			for _, route := range []string{"/.well-known/c4c.json", "/capabilities.json"} {
				raw, err := os.ReadFile(filepath.Join(base, "hosts", r.Host, strings.TrimPrefix(route, "/")))
				if err != nil {
					return Manifest{}, err
				}
				if err = b.add(Route{Host: r.Host, Path: route, Site: r.SiteID, Class: "c4c_manifest", Format: "json"}, raw); err != nil {
					return Manifest{}, err
				}
			}
		}
	}
	if err = b.add(Route{Host: v1.PublicHostname, Path: "/api/public/v1/openapi.json", Site: v1.ID, Class: "public_openapi", Format: "json"}, openAPI(v1.PublicHostname)); err != nil {
		return Manifest{}, err
	}
	if err = writeJSON(filepath.Join(b.root, CatalogFile), b.c); err != nil {
		return Manifest{}, err
	}
	if err = writeJSON(filepath.Join(b.root, "policy.json"), routePolicy()); err != nil {
		return Manifest{}, err
	}
	if err = writeJSON(filepath.Join(b.root, "pair-differences.json"), b.differences()); err != nil {
		return Manifest{}, err
	}
	b.m.Files, err = inventory(b.root)
	if err != nil {
		return Manifest{}, err
	}
	b.m.Hash, err = sign(b.m)
	if err != nil {
		return Manifest{}, err
	}
	if err = writeJSON(filepath.Join(b.root, ManifestFile), b.m); err != nil {
		return Manifest{}, err
	}
	if _, err = Verify(cfg, b.root); err != nil {
		return Manifest{}, err
	}
	if _, err = os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		return Manifest{}, errors.New("release destination already exists")
	}
	return b.m, os.Rename(b.root, output)
}

func (p PlanRow) Passes(a corpus.EditorialArticle, hash string) bool {
	return p.SourceID == a.ID && p.Revision == a.Revision && p.Hub == a.HubID && p.RecordHash == hash && p.Passages == len(a.Claims)
}
func recordHashes(file string) (map[string]string, error) {
	var records []json.RawMessage
	if err := readJSON(file, &records); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, raw := range records {
		var a struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		var c bytes.Buffer
		if err := json.Compact(&c, raw); err != nil {
			return nil, err
		}
		out[a.ID] = Digest(c.Bytes())
	}
	return out, nil
}
func makePage(p corpus.Page, s config.SiteConfig, variant string, row PlanRow, recordHash string, body []byte) Page {
	group := p.TreatmentID
	if variant != "" {
		group = ""
	}
	ah := ""
	if p.PageType == "article" {
		ah = Digest(articlePattern.Find(body))
	}
	return Page{ID: p.ID, SiteID: s.ID, SourceID: p.ID, PairID: row.PairID, Kind: p.PageType, Variant: variant, Group: group, Hub: p.HubID, Host: s.PublicHostname,
		Path: p.CanonicalPath, Title: p.Title, Description: p.Description, RecordHash: recordHash, BodyHash: Digest(body), ArticleHash: ah, Files: map[string]string{}}
}
func addDonorLinks(body []byte, v1, v0 config.SiteConfig, reverse bool) []byte {
	a := fmt.Sprintf("<a href=\"https://%s/\">A</a>", html.EscapeString(v1.PublicHostname))
	b := fmt.Sprintf("<a href=\"https://%s/\">B</a>", html.EscapeString(v0.PublicHostname))
	if reverse {
		a, b = b, a
	}
	links := fmt.Sprintf("<p>Climate guides: %s · %s</p></div></main>", a, b)
	return bytes.Replace(body, []byte("</div></main>"), []byte(links), 1)
}
func neutralBody(p corpus.Page, body []byte) []byte {
	if p.PageType == "article" {
		return body
	}
	text := string(body)
	text = strings.ReplaceAll(text, "Additional representations are assigned in balanced groups within each topic.", "The two editions use the same set of articles and publication date.")
	text = strings.ReplaceAll(text, "Use the public canonical pages and follow robots.txt and HTTP rate-limit responses. Where alternate formats are available, the article identifies them. The capabilities document may be fetched without authentication.", "Read the public pages and follow robots.txt and HTTP rate-limit responses. Machine representations may be available where announced.")
	return []byte(text)
}
func enhancedRecord(a corpus.EditorialArticle) corpus.EditorialArticle {
	var names []string
	for _, c := range a.Claims {
		for _, r := range c.Inputs {
			if a.SiteID == "site-b" {
				m := modelID.FindStringSubmatch(r.Locator)
				if len(m) == 4 {
					n := "Claude " + strings.ToUpper(m[1][:1]) + m[1][1:] + " " + m[2] + "." + m[3]
					if !slices.Contains(names, n) {
						names = append(names, n)
					}
				}
			} else if len(names) == 0 {
				p := strings.Split(r.Locator, ".")
				if len(p) > 1 {
					names = append(names, p[len(p)-1])
				}
			}
		}
	}
	slices.Sort(names)
	if len(names) > 0 {
		a.Title = strings.Join(names, " / ") + " — " + a.Title
	}
	a.Description = a.Answer
	return a
}

func (b *build) publication(p Page, s config.SiteConfig, body []byte, a corpus.EditorialArticle, article bool, sources map[string]corpus.EditorialSource) error {
	p.Revision = a.Revision
	full := p.Variant == "v1" || p.Variant == "" && article && p.Group != "base"
	if !article {
		full = false
	}
	raw, err := renderPage(p, s, b.m.Published, body, full, a)
	if err != nil {
		return err
	}
	r := Route{Host: p.Host, Path: p.Path, File: filepath.ToSlash(filepath.Join("hosts", p.Host, fileForPath(p.Path))), Site: p.SiteID, Page: p.ID,
		Group: p.Group, Class: "content_html", Format: "html"}
	if err = b.add(r, raw); err != nil {
		return err
	}
	p.Files["html"] = Digest(raw)
	if full {
		base := corpus.Page{ID: p.ID, CanonicalURL: p.URL(), PublishedAt: b.m.Published}
		formats := corpus.PublicationFormats(base, a, sources)
		for _, format := range []string{"markdown", "json", "evidence"} {
			route, class, typ := machineRoute(p.ID, format)
			data := formats[format]
			if p.Variant == "v1" && format == "evidence" {
				record := b.c.Publications[len(b.c.Publications)-1]
				fragments := b.c.Fragments[len(b.c.Fragments)-len(record.Fragments):]
				doc := map[string]any{"schema": "twins-article-evidence.v1", "publication": record, "items": fragments}
				data, err = json.MarshalIndent(doc, "", "  ")
				if err != nil {
					return err
				}
				data = append(data, '\n')
			}
			if err = b.add(Route{Host: p.Host, Path: route, Site: p.SiteID, Page: p.ID, Group: p.Group, Class: class, Format: typ, Canonical: p.URL()}, data); err != nil {
				return err
			}
			p.Files[format] = Digest(data)
		}
	}
	b.m.Pages = append(b.m.Pages, p)
	return nil
}

func (b *build) add(r Route, raw []byte) error {
	r.Size = len(raw)
	if r.File == "" {
		r.File = filepath.ToSlash(filepath.Join("hosts", r.Host, strings.TrimPrefix(r.Path, "/")))
	}
	if err := write(filepath.Join(b.root, r.File), raw); err != nil {
		return err
	}
	b.m.Routes = append(b.m.Routes, r)
	return nil
}
func write(file string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0750); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0640)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	return errors.Join(err, f.Close())
}
func writeJSON(file string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return write(file, append(raw, '\n'))
}

func (b *build) addCatalog(p Page, a corpus.EditorialArticle, sources map[string]corpus.EditorialSource, body []byte) error {
	record := Publication{ID: p.ID, SourceID: p.SourceID, URL: p.URL(), Title: p.Title, Hub: p.Hub, Revision: a.Revision, Language: a.Language, Author: a.Author, AsOf: a.Snapshot,
		Published: b.m.Published, Question: a.Question, Answer: a.Answer, RecordHash: p.RecordHash}
	for _, c := range a.Claims {
		if !bytes.Contains(body, []byte(`id="`+c.Anchor+`"`)) {
			return fmt.Errorf("unlinked fragment %s", c.ID)
		}
		f := Fragment{ID: c.ID, PageID: p.ID, SourceID: p.SourceID, Revision: a.Revision, Language: a.Language, AsOf: a.Snapshot, Published: b.m.Published, Text: c.Text, Context: c.Context,
			Anchor: c.Anchor, URL: p.URL() + "#" + c.Anchor, RecordHash: p.RecordHash, ContentHash: a.Review.ContentHash, InputHash: a.Review.InputHash, Method: a.Review.Method}
		for _, q := range c.Inputs {
			src := sources[q.SourceID]
			value := src.Facts[q.Locator]
			if len(value) == 0 {
				return fmt.Errorf("fragment %s has unresolved source", c.ID)
			}
			f.References = append(f.References, Reference{src.ID, q.Locator, src.URL, src.Publisher, src.Version, src.FactsHash, value})
		}
		record.Fragments = append(record.Fragments, c.ID)
		b.c.Fragments = append(b.c.Fragments, f)
	}
	b.c.Publications = append(b.c.Publications, record)
	return nil
}
