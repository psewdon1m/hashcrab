package twins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
)

const robots = "User-agent: *\nAllow: /\n"
const feedPath = "/feed.xml"

func machineRoute(id, format string) (string, string, string) {
	switch format {
	case "markdown":
		return "/machine/" + id + ".md", "content_markdown", "markdown"
	case "json":
		return "/machine/" + id + ".json", "content_json", "json"
	default:
		return "/api/evidence/" + id + ".json", "content_evidence", "evidence"
	}
}

func renderPage(p Page, s config.SiteConfig, published string, body []byte, full bool, a corpus.EditorialArticle) ([]byte, error) {
	var b bytes.Buffer
	esc := html.EscapeString
	fmt.Fprintf(&b, "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>%s</title><link rel=\"stylesheet\" href=\"/assets/site.css\">", esc(p.Title))
	if p.Variant != "v0" {
		origin := "https://" + p.Host
		u := p.URL()
		fmt.Fprintf(&b, "<meta name=\"description\" content=\"%s\"><link rel=\"canonical\" href=\"%s\"><meta property=\"og:title\" content=\"%s\"><meta property=\"og:description\" content=\"%s\"><meta property=\"og:url\" content=\"%s\"><meta property=\"og:type\" content=\"%s\"><meta property=\"og:image\" content=\"%s/assets/cover.svg\"><meta name=\"twitter:card\" content=\"summary\"><link rel=\"alternate\" type=\"application/rss+xml\" href=\"%s\">", esc(p.Description), u, esc(p.Title), esc(p.Description), u, map[bool]string{true: "article", false: "website"}[p.Kind == "article"], origin, feedPath)
		if p.Variant == "v1" {
			b.WriteString("<link rel=\"describedby\" href=\"/llms.txt\">")
		}
		if full {
			mime := map[string]string{"markdown": "text/markdown", "json": "application/json", "evidence": "application/json"}
			for _, f := range []string{"markdown", "json", "evidence"} {
				path, _, _ := machineRoute(p.ID, f)
				fmt.Fprintf(&b, "<link rel=\"alternate\" type=\"%s\" href=\"%s\">", mime[f], path)
			}
		}
		publisher, siteID, webID, breadcrumb := origin+"/#publisher", origin+"/#site", u+"#webpage", u+"#breadcrumbs"
		graph := []any{
			map[string]any{"@type": "Organization", "@id": publisher, "name": s.Author, "url": origin + "/"},
			map[string]any{"@type": "WebSite", "@id": siteID, "url": origin + "/", "name": s.Name, "publisher": ref(publisher), "inLanguage": "en"},
			map[string]any{"@type": "WebPage", "@id": webID, "url": u, "name": p.Title, "description": p.Description, "inLanguage": "en", "isPartOf": ref(siteID), "breadcrumb": ref(breadcrumb)},
		}
		items := []any{map[string]any{"@type": "ListItem", "position": 1, "name": s.Name, "item": origin + "/"}}
		if p.Path != "/" {
			items = append(items, map[string]any{"@type": "ListItem", "position": 2, "name": p.Title, "item": u})
		}
		graph = append(graph, map[string]any{"@type": "BreadcrumbList", "@id": breadcrumb, "itemListElement": items})
		if p.Kind == "article" {
			graph = append(graph, map[string]any{"@type": "Article", "@id": u + "#article", "identifier": p.ID, "version": a.Revision, "url": u, "headline": p.Title, "description": p.Description, "inLanguage": a.Language, "image": origin + "/assets/cover.svg", "datePublished": published, "mainEntityOfPage": ref(webID), "publisher": ref(publisher), "author": map[string]any{"@type": "Organization", "name": a.Author}})
		}
		raw, err := json.Marshal(map[string]any{"@context": "https://schema.org", "@graph": graph})
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "<script type=\"application/ld+json\">%s</script>", raw)
	}
	b.WriteString("</head>")
	b.Write(body)
	b.WriteString("</html>\n")
	return b.Bytes(), nil
}

func ref(id string) map[string]string { return map[string]string{"@id": id} }

func (b *build) support(r config.HostRole, s config.SiteConfig) error {
	origin := "https://" + r.Host
	policy := robots
	if r.Variant != "v0" {
		policy += "Sitemap: " + origin + "/sitemap-index.xml\n"
	}
	add := func(path, class, format string, raw []byte) error {
		return b.add(Route{Host: r.Host, Site: r.SiteID, Path: path, Class: class, Format: format}, raw)
	}
	if err := add("/robots.txt", "robots", "text", []byte(policy)); err != nil || r.Variant == "v0" {
		return err
	}
	var index, site, feed strings.Builder
	index.WriteString(xmlHeader + "<sitemapindex xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\"><sitemap><loc>" + origin + "/sitemap.xml</loc></sitemap></sitemapindex>\n")
	site.WriteString(xmlHeader + "<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">")
	fmt.Fprintf(&feed, xmlHeader+"<rss version=\"2.0\"><channel><title>%s</title><link>%s/</link><description>%s</description><language>en</language>", html.EscapeString(s.Name), origin, html.EscapeString(s.Name))
	var pages []Page
	for _, p := range b.m.Pages {
		if p.Host == r.Host {
			pages = append(pages, p)
		}
	}
	sort.Slice(pages, func(i, j int) bool { return pages[i].Path < pages[j].Path })
	published, err := time.Parse(time.RFC3339, b.m.Published)
	if err != nil {
		return err
	}
	for _, p := range pages {
		fmt.Fprintf(&site, "<url><loc>%s</loc></url>", html.EscapeString(p.URL()))
		if p.Kind == "article" {
			fmt.Fprintf(&feed, "<item><title>%s</title><link>%s</link><guid>%s</guid><description>%s</description><pubDate>%s</pubDate></item>", html.EscapeString(p.Title), p.URL(), p.URL(), html.EscapeString(p.Description), published.UTC().Format(time.RFC1123Z))
		}
	}
	site.WriteString("</urlset>\n")
	feed.WriteString("</channel></rss>\n")
	for _, v := range []struct{ path, class, raw string }{
		{"/sitemap-index.xml", "sitemap", index.String()},
		{"/sitemap.xml", "sitemap", site.String()},
		{feedPath, "feed", feed.String()},
	} {
		if err := add(v.path, v.class, "xml", []byte(v.raw)); err != nil {
			return err
		}
	}
	if r.Variant == "v1" {
		return add("/llms.txt", "llms", "markdown", b.llms(pages, s))
	}
	return nil
}

const xmlHeader = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"

func (b *build) llms(pages []Page, s config.SiteConfig) []byte {
	var out strings.Builder
	fmt.Fprintf(&out, "# %s\n\n> Reviewed guides to U.S. climate using published NOAA data.\n\n## Topics\n\n", s.Name)
	groups := map[string][]Page{}
	var hubs []string
	for _, p := range pages {
		switch p.Kind {
		case "hub":
			fmt.Fprintf(&out, "- [%s](%s)\n", mdLabel(p.Title), p.URL())
		case "article":
			if len(groups[p.Hub]) == 0 {
				hubs = append(hubs, p.Hub)
			}
			groups[p.Hub] = append(groups[p.Hub], p)
		}
	}
	sort.Strings(hubs)
	for _, h := range hubs {
		fmt.Fprintf(&out, "\n## %s\n\n", h)
		for _, p := range groups[h] {
			fmt.Fprintf(&out, "- [%s](%s)\n", mdLabel(p.Title), p.URL())
		}
	}
	out.WriteString("\n## Methodology and policies\n\n")
	for _, p := range pages {
		if p.Kind == "trust" {
			fmt.Fprintf(&out, "- [%s](%s)\n", mdLabel(p.Title), p.URL())
		}
	}
	origin := "https://" + s.PublicHostname
	fmt.Fprintf(&out, "\n## Protocol endpoints\n\n- [Evidence API description](%s/api/public/v1/openapi.json): OpenAPI JSON.\n- MCP Streamable HTTP: `POST %s/mcp` (MCP %s).\n", origin, origin, MCPVersion)
	return []byte(out.String())
}

func mdLabel(s string) string {
	return strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]").Replace(s)
}

func (b *build) differences() []map[string]any {
	out := make([]map[string]any, 0, 81)
	for _, row := range append(append([]PlanRow{}, b.m.Pairs...), b.m.Support...) {
		out = append(out, map[string]any{"sourceId": row.SourceID, "path": row.Path, "v0": row.V0ID, "v1": row.V1ID, "bodyEqual": true, "articleEqual": row.Kind == "article", "v1HeadAdditions": []string{"description", "canonical", "social preview", "RSS", "llms.txt", "JSON-LD"}})
	}
	return out
}

func routePolicy() map[string]any {
	return map[string]any{
		"schema": PolicyVersion, "c4c": "off", "html": map[string]any{"methods": []string{"GET", "HEAD"}, "cache": "public, max-age=300", "redirectStatus": 308, "missingStatus": 404, "withdrawnStatus": 410},
		"staticEquivalent": map[string]any{"cache": "public, max-age=300", "canonical": "Link to current HTML", "etag": true},
		"machineDiscovery": map[string]any{"indexing": "noindex", "cache": "public, max-age=300", "etag": true},
		"publicReader":     map[string]any{"indexing": "noindex", "cache": "no-store", "scope": "V1 published snapshot"},
		"robots":           map[string]any{"ai_search": "allow", "ai_training": "allow", "user_fetch": "allow", "unknown": "allow"},
	}
}
