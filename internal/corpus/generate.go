package corpus

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"html/template"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

var shellTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="{{.Language}}">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width,initial-scale=1">
  <title>{{.Title}} — {{.SiteName}}</title>
  <meta name="description" content="{{.Description}}">
  <link rel="canonical" href="{{.CanonicalURL}}">
  <meta property="og:title" content="{{.Title}}">
  <meta property="og:description" content="{{.Description}}">
  <meta property="og:url" content="{{.CanonicalURL}}">
  <meta property="og:image" content="https://{{.Hostname}}/assets/cover.svg">
  <link rel="stylesheet" href="/assets/site.css">
  {{range .Alternates}}<link rel="alternate" type="{{.Type}}" href="{{.URL}}">
  {{end}}<script type="application/ld+json">{{.JSONLD}}</script>
</head>
<body>
<a class="skip-link" href="#main-content">Skip to content</a>
<header class="site-header">
  <a class="site-name" href="/">{{.SiteName}}</a>
  <nav aria-label="Primary">{{range .Navigation}}<a href="{{.Path}}">{{.Title}}</a>{{end}}</nav>
</header>
<main><div id="main-content" tabindex="-1">
{{if .Fixture}}<p class="meta" role="status">Test fixture · synthetic corpus</p>{{end}}
{{.Body}}
</div></main>
<footer>
  <a href="/methodology/">Methodology</a>
  <a href="/sources/">Sources</a>
  <a href="/automation-policy/">Automation policy</a>
  <span>Snapshot {{.SnapshotVersion}}</span>
</footer>
</body>
</html>
`))

const siteCSS = `:root{color-scheme:light;--ink:#14202b;--muted:#52606d;--line:#c8d2dc;--accent:#145ea8;--paper:#fff;--soft:#f3f7fa}
*{box-sizing:border-box}body{margin:0;background:var(--paper);color:var(--ink);font:16px/1.65 system-ui,-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}
a{color:var(--accent)}a:focus-visible{outline:3px solid #ffbf47;outline-offset:2px}.site-header,main,footer{max-width:980px;margin:auto;padding:20px}
.site-header{display:flex;align-items:center;justify-content:space-between;border-bottom:1px solid var(--line)}.site-header nav{display:flex;gap:16px;flex-wrap:wrap}
.site-name{font-weight:750;text-decoration:none;font-size:1.2rem}h1,h2,h3{line-height:1.2}h1{font-size:clamp(2rem,7vw,3.5rem);max-width:18ch}
.summary{font-size:1.2rem;color:var(--muted);max-width:72ch}.cover{width:100%;height:auto;border:1px solid var(--line);background:var(--soft)}
.meta,.breadcrumbs{color:var(--muted);font-size:.92rem}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(230px,1fr));gap:16px;padding:0;list-style:none}
.grid li,.evidence{border:1px solid var(--line);padding:16px}.article-body{max-width:75ch}.article-body section{padding-block:8px}
table{border-collapse:collapse;width:100%}th,td{border:1px solid var(--line);padding:8px;text-align:left}code{background:var(--soft);padding:.1em .3em}
.skip-link:not(:focus){position:absolute;clip-path:inset(50%)}.skip-link:focus{display:block;padding:12px}
.table-scroll{overflow-x:auto}.table-scroll table{min-width:38rem}.table-scroll:focus-visible{outline:3px solid #936213}
caption{text-align:left;font-weight:650;margin-bottom:.35rem}.article-body,td{overflow-wrap:anywhere}.sources li{margin-block:.65rem}
.article-body h1{max-width:24ch}.table-scroll th{min-width:5rem}
footer{display:flex;gap:16px;flex-wrap:wrap;border-top:1px solid var(--line);color:var(--muted);font-size:.9rem;margin-top:40px}
@media(max-width:700px){.site-header{display:block}.site-header nav{margin-top:12px}main,.site-header,footer{padding:16px}}
`

type pageView struct {
	Language        string
	Title           string
	Description     string
	CanonicalURL    string
	Hostname        string
	SiteName        string
	SnapshotVersion string
	JSONLD          template.JS
	Body            template.HTML
	Navigation      []navLink
	Alternates      []alternate
	Fixture         bool
}

type navLink struct{ Path, Title string }
type alternate struct{ Type, URL string }

type urlSet struct {
	XMLName xml.Name     `xml:"urlset"`
	Xmlns   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}
type sitemapURL struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod"`
}
type sitemapIndex struct {
	XMLName xml.Name      `xml:"sitemapindex"`
	Xmlns   string        `xml:"xmlns,attr"`
	Maps    []sitemapItem `xml:"sitemap"`
}
type sitemapItem struct {
	Loc     string `xml:"loc"`
	LastMod string `xml:"lastmod"`
}

func Generate(cfg config.Config, output string) (Manifest, error) {
	if output == "" {
		output = cfg.Paths.Generated
	}
	if _, err := os.Stat(output); err == nil {
		return Manifest{}, fmt.Errorf("output %s already exists; generate into an empty release directory", output)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Manifest{}, err
	}
	input, err := loadEditorial(cfg)
	if err != nil {
		return Manifest{}, err
	}
	if err := os.MkdirAll(filepath.Dir(output), 0o750); err != nil {
		return Manifest{}, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(output), ".hashcrab-build-")
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(tmp)
	// Match the permissions of a release directory used by the edge.
	if err := os.Chmod(tmp, 0o750); err != nil {
		return Manifest{}, err
	}
	manifest, err := generateRelease(cfg, tmp, input)
	if err != nil {
		return Manifest{}, err
	}
	if _, err := os.Lstat(output); !errors.Is(err, os.ErrNotExist) {
		return Manifest{}, fmt.Errorf("cannot publish to %s: destination exists or cannot be inspected", output)
	}
	return manifest, os.Rename(tmp, output)
}

func generateRelease(cfg config.Config, output string, input editorialInput) (Manifest, error) {
	published, err := time.Parse(time.RFC3339, cfg.Experiment.PlannedPublishedAt)
	if err != nil || published.Location() != time.UTC {
		return Manifest{}, errors.New("planned publication must be UTC")
	}
	manifest := Manifest{
		Schema: "corpus-manifest.v1", ExperimentID: cfg.Experiment.ID,
		ProtocolVersion: cfg.Experiment.ProtocolVersion, SeedVersion: cfg.Experiment.Seed,
		GeneratorVersion:   cfg.Experiment.GeneratorVersion,
		SnapshotVersion:    cfg.Experiment.SnapshotVersion,
		PlannedPublishedAt: published.Format(time.RFC3339),
		LLMSTxtEnabled:     cfg.Experiment.LLMSTxtEnabled,
	}
	for _, site := range cfg.Sites {
		manifest.Sites = append(manifest.Sites, ManifestSite{
			ID: site.ID, Name: site.Name, TopicType: site.TopicType, Language: site.Language,
			PublicHostname: site.PublicHostname, AgentHostname: site.AgentHostname, Author: site.Author,
		})
		pages := buildSitePages(cfg, site, published)
		if input.Report.Mode == "editorial" {
			pages, err = editorialPages(cfg, site, pages, input)
			if err != nil {
				return Manifest{}, err
			}
		}
		manifest.Pages = append(manifest.Pages, pages...)
	}
	sort.Slice(manifest.Pages, func(i, j int) bool { return manifest.Pages[i].ID < manifest.Pages[j].ID })

	for i := range manifest.Pages {
		page := &manifest.Pages[i]
		site, _ := findSite(cfg, page.SiteID)
		body := renderBody(site, *page, manifest.Pages)
		article, hasArticle := input.Articles[page.ID]
		if input.Report.Mode == "editorial" {
			if hasArticle {
				body = renderEditorialArticle(site, *page, article, input.Sources)
			} else {
				body = renderEditorialLanding(site, *page, manifest.Pages, input)
			}
		}
		htmlBytes, err := renderShell(cfg, site, *page, body)
		if err != nil {
			return Manifest{}, err
		}
		siteRoot := filepath.Join(output, "hosts", site.PublicHostname)
		htmlRel := fileForCanonical(page.CanonicalPath)
		hash, err := writeArtifact(siteRoot, htmlRel, htmlBytes)
		if err != nil {
			return Manifest{}, err
		}
		page.CanonicalHash = hash
		page.Artifacts = map[string]string{"html": hash}
		if page.PageType == "article" && page.TreatmentID != "base" {
			var err error
			if hasArticle {
				err = writeEditorialArtifacts(siteRoot, page, article, input.Sources)
			} else {
				err = writeMachineArtifacts(siteRoot, page)
			}
			if err != nil {
				return Manifest{}, err
			}
		}
	}
	for _, site := range cfg.Sites {
		if err := writeSiteSupport(cfg, site, output, manifest.Pages); err != nil {
			return Manifest{}, err
		}
		if err := writeAgentHost(site, output, manifest.Pages); err != nil {
			return Manifest{}, err
		}
	}
	if err := writeNginxMaps(cfg, output, manifest.Pages); err != nil {
		return Manifest{}, err
	}
	if err := writePageTypeRegistry(output); err != nil {
		return Manifest{}, err
	}
	unsigned := manifest
	unsigned.ManifestHash = ""
	canonical, _ := json.Marshal(unsigned)
	sum := sha256.Sum256(canonical)
	manifest.ManifestHash = hex.EncodeToString(sum[:])
	data, _ := json.MarshalIndent(manifest, "", "  ")
	data = append(data, '\n')
	if _, err := writeArtifact(output, "corpus-manifest.json", data); err != nil {
		return Manifest{}, err
	}
	if _, err := writeArtifact(output, "content-snapshot.json", data); err != nil {
		return Manifest{}, err
	}
	if err := writeReleaseIndex(output, manifest.ManifestHash, input.Report); err != nil {
		return Manifest{}, err
	}
	if input.Report.Mode == "editorial" {
		if err := verifyEditorialLinks(output, manifest); err != nil {
			return Manifest{}, err
		}
	}
	return manifest, nil
}

func buildSitePages(cfg config.Config, site config.SiteConfig, published time.Time) []Page {
	when := published.Format(time.RFC3339)
	baseURL := "https://" + site.PublicHostname
	pages := []Page{{
		ID: site.ID + "-home", SiteID: site.ID, StableID: "home", CanonicalPath: "/",
		CanonicalURL: baseURL + "/", PageType: "home", Title: site.Name,
		Description: "A controlled public information corpus for reproducible crawler observation.",
		PublishedAt: when, ContentModifiedAt: when,
	}}
	for _, hub := range site.Hubs {
		pages = append(pages, Page{
			ID: site.ID + "-hub-" + hub.ID, SiteID: site.ID, StableID: "hub-" + hub.ID,
			CanonicalPath: "/topics/" + hub.ID + "/", CanonicalURL: baseURL + "/topics/" + hub.ID + "/",
			HubID: hub.ID, PageType: "hub", Title: hub.Title,
			Description: "A structured collection of reference pages about " + strings.ToLower(hub.Title) + ".",
			PublishedAt: when, ContentModifiedAt: when,
		})
	}
	for _, trust := range []struct{ id, title, description string }{
		{"about", "About this case study", "Purpose, authorship and scope of this controlled information resource."},
		{"methodology", "Methodology", "How content, treatments and observation windows are prepared and frozen."},
		{"sources", "Sources and evidence", "Source selection, citation and evidence rules used by this corpus."},
		{"automation-policy", "Automation policy", "Public rules for search, AI and other automated access."},
	} {
		pages = append(pages, Page{
			ID: site.ID + "-" + trust.id, SiteID: site.ID, StableID: trust.id,
			CanonicalPath: "/" + trust.id + "/", CanonicalURL: baseURL + "/" + trust.id + "/",
			PageType: "trust", Title: trust.title, Description: trust.description,
			PublishedAt: when, ContentModifiedAt: when,
		})
	}
	for _, hub := range site.Hubs {
		for _, tier := range []string{"low", "medium", "high"} {
			ids := make([]string, 6)
			for n := 1; n <= 6; n++ {
				ids[n-1] = fmt.Sprintf("%s-%s-%s-%02d", site.ID, hub.ID, tier, n)
			}
			stratum := strings.Join([]string{site.ID, hub.ID, tier, cfg.Experiment.PublicationBatch}, "/")
			assignments, _ := Assign(cfg.Experiment.Seed, stratum, ids)
			byID := map[string]Assignment{}
			for _, a := range assignments {
				byID[a.PageID] = a
			}
			for n, id := range ids {
				a := byID[id]
				title := fmt.Sprintf("%s field note %02d: %s complexity", hub.Title, n+1, tier)
				pages = append(pages, Page{
					ID: id, SiteID: site.ID, StableID: id,
					CanonicalPath: "/articles/" + id + "/", CanonicalURL: baseURL + "/articles/" + id + "/",
					HubID: hub.ID, PageType: "article", ComplexityTier: tier,
					PublicationBatch: cfg.Experiment.PublicationBatch, Title: title,
					Description: fmt.Sprintf("A %s-complexity reference page in the %s collection.", tier, hub.Title),
					TreatmentID: a.TreatmentID, StratumID: stratum, AssignmentHash: a.AssignmentHash,
					PublishedAt: when, ContentModifiedAt: when,
				})
			}
		}
	}
	return pages
}

func renderShell(cfg config.Config, site config.SiteConfig, page Page, body template.HTML) ([]byte, error) {
	ld := map[string]any{
		"@context": "https://schema.org", "@type": map[bool]string{true: "Article", false: "WebPage"}[page.PageType == "article"],
		"headline": page.Title, "description": page.Description, "mainEntityOfPage": page.CanonicalURL,
		"datePublished": page.PublishedAt, "dateModified": page.ContentModifiedAt,
		"author":    map[string]string{"@type": "Organization", "name": site.Author},
		"publisher": map[string]string{"@type": "Organization", "name": site.Author, "url": "https://" + site.PublicHostname + "/about/"},
		"image":     "https://" + site.PublicHostname + "/assets/cover.svg",
	}
	ldBytes, _ := json.Marshal(ld)
	view := pageView{
		Language: site.Language, Title: page.Title, Description: page.Description,
		CanonicalURL: page.CanonicalURL, Hostname: site.PublicHostname, SiteName: site.Name,
		SnapshotVersion: cfg.Experiment.SnapshotVersion, JSONLD: template.JS(ldBytes), Body: body,
		Fixture: cfg.Content.EffectiveMode() == "fixture",
	}
	for _, hub := range site.Hubs {
		view.Navigation = append(view.Navigation, navLink{"/topics/" + hub.ID + "/", hub.Title})
	}
	if page.PageType == "article" && page.TreatmentID != "base" {
		view.Alternates = []alternate{
			{"text/markdown", "https://" + site.PublicHostname + "/machine/" + page.ID + ".md"},
			{"application/json", "https://" + site.PublicHostname + "/machine/" + page.ID + ".json"},
			{"application/json", "https://" + site.PublicHostname + "/api/evidence/" + page.ID + ".json"},
		}
	}
	if page.PageType == "article" && page.TreatmentID == "gateway" {
		view.Alternates = append(view.Alternates, alternate{"application/c4c+json", "https://" + site.AgentHostname + "/.well-known/c4c.json"})
	}
	var out bytes.Buffer
	if err := shellTemplate.Execute(&out, view); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func renderBody(site config.SiteConfig, page Page, pages []Page) template.HTML {
	escape := html.EscapeString
	switch page.PageType {
	case "home":
		var b strings.Builder
		fmt.Fprintf(&b, "<h1>%s</h1><p class=\"summary\">%s</p>", escape(page.Title), escape(page.Description))
		b.WriteString("<img class=\"cover\" src=\"/assets/cover.svg\" width=\"1200\" height=\"360\" alt=\"Abstract diagram of the controlled information corpus\">")
		b.WriteString("<h2>Collections</h2><ul class=\"grid\">")
		for _, hub := range site.Hubs {
			fmt.Fprintf(&b, "<li><h3><a href=\"/topics/%s/\">%s</a></h3><p>Eighteen controlled pages across three complexity tiers.</p></li>", escape(hub.ID), escape(hub.Title))
		}
		b.WriteString("</ul><p><a href=\"/methodology/\">Read the publication and experiment methodology</a>.</p>")
		return template.HTML(b.String())
	case "hub":
		var b strings.Builder
		fmt.Fprintf(&b, "<p class=\"breadcrumbs\"><a href=\"/\">Home</a></p><h1>%s</h1><p class=\"summary\">%s</p><ul class=\"grid\">", escape(page.Title), escape(page.Description))
		for _, candidate := range pages {
			if candidate.SiteID == page.SiteID && candidate.PageType == "article" && candidate.HubID == page.HubID {
				fmt.Fprintf(&b, "<li><a href=\"%s\">%s</a><p>%s</p></li>", escape(candidate.CanonicalPath), escape(candidate.Title), escape(candidate.Description))
			}
		}
		b.WriteString("</ul>")
		return template.HTML(b.String())
	case "trust":
		return template.HTML(fmt.Sprintf("<p class=\"breadcrumbs\"><a href=\"/\">Home</a></p><h1>%s</h1><p class=\"summary\">%s</p><section><h2>Public commitment</h2><p>This site publishes the same canonical content to ordinary unauthenticated users and automated clients. Machine-facing representations are assigned before publication and remain frozen throughout the observation window.</p></section><section><h2>Contact and accountability</h2><p>HashCrab Research maintains this case study. Operational incidents and material changes are recorded in the experiment audit trail.</p></section>", escape(page.Title), escape(page.Description)))
	default:
		hubTitle := page.HubID
		for _, hub := range site.Hubs {
			if hub.ID == page.HubID {
				hubTitle = hub.Title
			}
		}
		sections := 2
		if page.ComplexityTier == "medium" {
			sections = 3
		} else if page.ComplexityTier == "high" {
			sections = 4
		}
		var b strings.Builder
		fmt.Fprintf(&b, "<p class=\"breadcrumbs\"><a href=\"/\">Home</a> / <a href=\"/topics/%s/\">%s</a></p>", escape(page.HubID), escape(hubTitle))
		fmt.Fprintf(&b, "<article class=\"article-body\"><h1>%s</h1><p class=\"summary\">%s</p>", escape(page.Title), escape(page.Description))
		fmt.Fprintf(&b, "<p class=\"meta\">Published <time datetime=\"%s\">%s</time> · Author: <a href=\"/about/\">%s</a></p>", escape(page.PublishedAt), escape(page.PublishedAt[:10]), escape(site.Author))
		sectionData := []struct{ id, title, text string }{
			{"scope", "Scope and definition", "This note defines a bounded concept and records the conditions under which it is useful. Stable terminology makes the page independently understandable and supports comparison across observation windows."},
			{"method", "Method", "The material is organized from a visible source record, a concise claim and an explicit limitation. The publication pipeline assigns presentation treatment only after the content structure is fixed."},
			{"observations", "Observations", "The resulting page can be fetched as canonical HTML. Where the assigned treatment permits it, equivalent machine-readable artifacts retain the same stable identifier, dates and source hash."},
			{"limitations", "Limitations", "This case study does not prove that a topic causes crawler behavior. The three sites share a parent domain. Causal interpretation is restricted to randomized page-level treatments within a site."},
		}
		for i := 0; i < sections; i++ {
			s := sectionData[i]
			fmt.Fprintf(&b, "<section id=\"%s\"><h2>%s</h2><p>%s</p></section>", s.id, s.title, s.text)
		}
		b.WriteString("<section id=\"evidence\" class=\"evidence\"><h2>Evidence and source</h2><p>This page is part of a versioned content snapshot. Its canonical bytes and derived artifacts are SHA-256 addressed.</p><p>Primary reference: <a href=\"https://www.rfc-editor.org/\">RFC Editor</a>. Experiment method: <a href=\"/methodology/\">methodology</a>.</p></section></article>")
		return template.HTML(b.String())
	}
}

func writeMachineArtifacts(siteRoot string, page *Page) error {
	md := fmt.Sprintf("# %s\n\n%s\n\n## Scope and definition\n\nThis machine-readable representation describes the same publication as the canonical HTML.\n\n## Method\n\nThe representation is generated from the immutable page record and carries the same stable ID and dates.\n\n## Limitations\n\nComparisons across sites sharing one parent domain are descriptive.\n\nSource: %s\n", page.Title, page.Description, page.CanonicalURL)
	hash, err := writeArtifact(siteRoot, filepath.ToSlash(filepath.Join("machine", page.ID+".md")), []byte(md))
	if err != nil {
		return err
	}
	page.Artifacts["markdown"] = hash
	payload := map[string]any{"schema": "content-representation.v1", "id": page.ID, "title": page.Title, "description": page.Description, "canonicalUrl": page.CanonicalURL, "publishedAt": page.PublishedAt, "contentModifiedAt": page.ContentModifiedAt, "treatment": page.TreatmentID}
	data, _ := json.MarshalIndent(payload, "", "  ")
	hash, err = writeArtifact(siteRoot, filepath.ToSlash(filepath.Join("machine", page.ID+".json")), append(data, '\n'))
	if err != nil {
		return err
	}
	page.Artifacts["json"] = hash
	evidence := map[string]any{
		"schema": "evidence.v1", "articleId": page.ID, "canonicalUrl": page.CanonicalURL + "#evidence",
		"publishedAt": page.PublishedAt, "contentModifiedAt": page.ContentModifiedAt,
		"items": []map[string]any{{"id": page.ID + "-ev-01", "text": "This page belongs to a versioned controlled content snapshot.", "context": "Baseline crawler observation", "sourceLocator": "section:evidence", "confidence": 1.0}},
	}
	data, _ = json.MarshalIndent(evidence, "", "  ")
	hash, err = writeArtifact(siteRoot, filepath.ToSlash(filepath.Join("api", "evidence", page.ID+".json")), append(data, '\n'))
	if err != nil {
		return err
	}
	page.Artifacts["evidence"] = hash
	return nil
}

func writeSiteSupport(cfg config.Config, site config.SiteConfig, output string, pages []Page) error {
	root := filepath.Join(output, "hosts", site.PublicHostname)
	if _, err := writeArtifact(root, "assets/site.css", []byte(siteCSS)); err != nil {
		return err
	}
	cover := fmt.Sprintf("<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"1200\" height=\"360\" viewBox=\"0 0 1200 360\" role=\"img\" aria-labelledby=\"t d\"><title id=\"t\">%s</title><desc id=\"d\">Controlled corpus topology</desc><rect width=\"1200\" height=\"360\" fill=\"#f3f7fa\"/><g fill=\"none\" stroke=\"#145ea8\" stroke-width=\"4\"><path d=\"M120 180h200m80 0h200m80 0h200\"/><circle cx=\"120\" cy=\"180\" r=\"56\"/><rect x=\"320\" y=\"120\" width=\"80\" height=\"120\"/><circle cx=\"650\" cy=\"180\" r=\"56\"/><rect x=\"880\" y=\"120\" width=\"160\" height=\"120\"/></g></svg>", html.EscapeString(site.Name))
	if _, err := writeArtifact(root, "assets/cover.svg", []byte(cover)); err != nil {
		return err
	}
	var urls []sitemapURL
	for _, page := range pages {
		if page.SiteID == site.ID {
			urls = append(urls, sitemapURL{Loc: page.CanonicalURL, LastMod: page.ContentModifiedAt[:10]})
		}
	}
	sort.Slice(urls, func(i, j int) bool { return urls[i].Loc < urls[j].Loc })
	setBytes, _ := xml.MarshalIndent(urlSet{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9", URLs: urls}, "", "  ")
	setBytes = append([]byte(xml.Header), append(setBytes, '\n')...)
	if _, err := writeArtifact(root, "sitemaps/content-0001.xml", setBytes); err != nil {
		return err
	}
	indexBytes, _ := xml.MarshalIndent(sitemapIndex{Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9", Maps: []sitemapItem{{Loc: "https://" + site.PublicHostname + "/sitemaps/content-0001.xml", LastMod: cfg.Experiment.PlannedPublishedAt[:10]}}}, "", "  ")
	indexBytes = append([]byte(xml.Header), append(indexBytes, '\n')...)
	if _, err := writeArtifact(root, "sitemap-index.xml", indexBytes); err != nil {
		return err
	}
	robots := fmt.Sprintf("User-agent: *\nDisallow: /admin/\nDisallow: /internal/\n\nSitemap: https://%s/sitemap-index.xml\n", site.PublicHostname)
	if _, err := writeArtifact(root, "robots.txt", []byte(robots)); err != nil {
		return err
	}
	var rss strings.Builder
	fmt.Fprintf(&rss, "<?xml version=\"1.0\" encoding=\"UTF-8\"?><rss version=\"2.0\"><channel><title>%s</title><link>https://%s/</link><description>Controlled public reference corpus</description>", html.EscapeString(site.Name), site.PublicHostname)
	count := 0
	for _, page := range pages {
		if page.SiteID == site.ID && page.PageType == "article" && count < 20 {
			fmt.Fprintf(&rss, "<item><guid isPermaLink=\"true\">%s</guid><title>%s</title><link>%s</link><pubDate>%s</pubDate><description>%s</description></item>", page.CanonicalURL, html.EscapeString(page.Title), page.CanonicalURL, timeMust(page.PublishedAt).Format(time.RFC1123Z), html.EscapeString(page.Description))
			count++
		}
	}
	rss.WriteString("</channel></rss>\n")
	if _, err := writeArtifact(root, "feed.xml", []byte(rss.String())); err != nil {
		return err
	}
	if cfg.Experiment.LLMSTxtEnabled {
		var llms strings.Builder
		fmt.Fprintf(&llms, "# %s\n\n> Controlled public reference corpus.\n\n## Core pages\n", site.Name)
		for _, hub := range site.Hubs {
			fmt.Fprintf(&llms, "- [%s](https://%s/topics/%s/)\n", hub.Title, site.PublicHostname, hub.ID)
		}
		if _, err := writeArtifact(root, "llms.txt", []byte(llms.String())); err != nil {
			return err
		}
	}
	return nil
}

func writeAgentHost(site config.SiteConfig, output string, pages []Page) error {
	root := filepath.Join(output, "hosts", site.AgentHostname)
	var gateway []map[string]string
	for _, page := range pages {
		if page.SiteID == site.ID && page.TreatmentID == "gateway" {
			gateway = append(gateway, map[string]string{"pageId": page.ID, "canonicalUrl": page.CanonicalURL})
		}
	}
	payload := map[string]any{"schema": "c4c-discovery.v1", "mode": "OFF", "siteId": site.ID, "canonicalHost": site.PublicHostname, "capabilityEndpoint": "https://" + site.AgentHostname + "/capabilities.json", "eligiblePages": gateway}
	data, _ := json.MarshalIndent(payload, "", "  ")
	if _, err := writeArtifact(root, ".well-known/c4c.json", append(data, '\n')); err != nil {
		return err
	}
	capability := []byte("{\n  \"schema\": \"capability.v1\",\n  \"mode\": \"OFF\",\n  \"levels\": [\"fetch\"]\n}\n")
	_, err := writeArtifact(root, "capabilities.json", capability)
	return err
}

func writeNginxMaps(cfg config.Config, output string, pages []Page) error {
	type route struct{ host, path, siteID, pageID, treatmentID, experimentID, class, representation string }
	var routes []route
	for _, page := range pages {
		site, _ := findSite(cfg, page.SiteID)
		experimentID := ""
		if page.TreatmentID != "" {
			experimentID = cfg.Experiment.ID
		}
		routes = append(routes, route{site.PublicHostname, page.CanonicalPath, page.SiteID, page.ID, page.TreatmentID, experimentID, "content_html", "html"})
		if page.PageType == "article" && page.TreatmentID != "base" {
			routes = append(routes,
				route{site.PublicHostname, "/machine/" + page.ID + ".md", page.SiteID, page.ID, page.TreatmentID, experimentID, "content_markdown", "markdown"},
				route{site.PublicHostname, "/machine/" + page.ID + ".json", page.SiteID, page.ID, page.TreatmentID, experimentID, "content_json", "json"},
				route{site.PublicHostname, "/api/evidence/" + page.ID + ".json", page.SiteID, page.ID, page.TreatmentID, experimentID, "evidence_api", "json"},
			)
		}
	}
	for _, site := range cfg.Sites {
		for _, support := range []struct{ path, class, representation string }{
			{"/robots.txt", "discovery_robots", "text"}, {"/sitemap-index.xml", "discovery_sitemap", "xml"},
			{"/sitemaps/content-0001.xml", "discovery_sitemap", "xml"}, {"/feed.xml", "discovery_feed", "xml"},
			{"/assets/site.css", "asset", "css"}, {"/assets/cover.svg", "asset", "svg"},
		} {
			routes = append(routes, route{host: site.PublicHostname, path: support.path, siteID: site.ID, class: support.class, representation: support.representation})
		}
		routes = append(routes,
			route{host: site.AgentHostname, path: "/.well-known/c4c.json", siteID: site.ID, experimentID: cfg.Experiment.ID, class: "c4c_manifest", representation: "json"},
			route{host: site.AgentHostname, path: "/capabilities.json", siteID: site.ID, experimentID: cfg.Experiment.ID, class: "c4c_manifest", representation: "json"},
		)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Generated route registry; do not edit.\nmap $host $hashcrab_content_snapshot_version {\n  default \"%s\";\n}\n\n", cfg.Experiment.SnapshotVersion)
	b.WriteString("map $host $hashcrab_default_site_id {\n  default \"\";\n")
	for _, site := range cfg.Sites {
		fmt.Fprintf(&b, "  \"%s\" \"%s\";\n  \"%s\" \"%s\";\n", site.PublicHostname, site.ID, site.AgentHostname, site.ID)
	}
	b.WriteString("}\n\n")
	for _, spec := range []struct{ variable, fallback string }{
		{"hashcrab_site_id", "$hashcrab_default_site_id"}, {"hashcrab_page_id", "\"\""}, {"hashcrab_treatment_id", "\"\""},
		{"hashcrab_experiment_id", "\"\""}, {"hashcrab_route_class", "\"unknown\""}, {"hashcrab_representation", "\"other\""},
	} {
		fmt.Fprintf(&b, "map \"$host$uri\" $%s {\n  default %s;\n", spec.variable, spec.fallback)
		for _, item := range routes {
			value := ""
			switch spec.variable {
			case "hashcrab_site_id":
				value = item.siteID
			case "hashcrab_page_id":
				value = item.pageID
			case "hashcrab_treatment_id":
				value = item.treatmentID
			case "hashcrab_experiment_id":
				value = item.experimentID
			case "hashcrab_route_class":
				value = item.class
			case "hashcrab_representation":
				value = item.representation
			}
			fmt.Fprintf(&b, "  \"%s%s\" \"%s\";\n", item.host, item.path, value)
			if item.class == "content_html" {
				fmt.Fprintf(&b, "  \"%s%sindex.html\" \"%s\";\n", item.host, item.path, value)
			}
		}
		b.WriteString("}\n\n")
	}
	_, err := writeArtifact(output, "nginx/hashcrab-maps.conf", []byte(b.String()))
	return err
}

func writePageTypeRegistry(output string) error {
	registry := map[string]any{"version": 1, "pageTypes": map[string]any{
		"home":    map[string]any{"status": 200, "rendering": "server", "indexing": "index", "canonical": "self", "sitemap": "content"},
		"hub":     map[string]any{"status": 200, "rendering": "server", "indexing": "index", "canonical": "self", "sitemap": "content"},
		"article": map[string]any{"status": 200, "rendering": "server", "indexing": "index", "canonical": "self", "sitemap": "content"},
		"trust":   map[string]any{"status": 200, "rendering": "server", "indexing": "index", "canonical": "self", "sitemap": "content"},
	}}
	data, _ := json.MarshalIndent(registry, "", "  ")
	_, err := writeArtifact(output, "page-types.json", append(data, '\n'))
	return err
}

func writeArtifact(root, relative string, data []byte) (string, error) {
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o640); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func fileForCanonical(path string) string {
	if path == "/" {
		return "index.html"
	}
	return strings.TrimPrefix(path, "/") + "index.html"
}

func findSite(cfg config.Config, id string) (config.SiteConfig, bool) {
	for _, site := range cfg.Sites {
		if site.ID == id {
			return site, true
		}
	}
	return config.SiteConfig{}, false
}

func hostForPage(cfg config.Config, page Page) string {
	site, _ := findSite(cfg, page.SiteID)
	return site.PublicHostname
}

func timeMust(value string) time.Time {
	t, _ := time.Parse(time.RFC3339, value)
	return t
}
