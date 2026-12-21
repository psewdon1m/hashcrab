package corpus

import (
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"slices"
	"sort"
	"strings"

	"github.com/hashcrab/hashcrab/internal/config"
)

var editorCopy = map[string]struct{ intro, method, example string }{
	"site-a": {"Check which browser version a web feature set requires and what a fallback changes.",
		"The compatibility calculations use a fixed MDN Browser Compatibility Data release. Each browser's floor is the highest minimum version among the required features. Entries with conditions or ambiguous version boundaries are excluded.",
		"A dialog can work before a particular selector used to style it. Try the version matrix for the whole component, then compare it with the simpler implementation."},
	"site-b": {"Compare documented language model versions against a concrete API workload, coverage requirement or budget.",
		"The comparisons use fixed model identifiers and a dated snapshot of provider documentation. Token budgets include overhead and the reserved response. Estimates multiply volume by the applicable rate. Workload assumptions and exclusions are shown on each page.",
		"Start with the amount of text and response space you need. An option can fit the context and still exceed its separate output cap."},
	"site-c": {"Compare monthly climate normals for US places using observations from named NOAA stations.",
		"The articles use 1991–2020 monthly station normals. Each calculation retains the station ID and reporting month. Conversion and comparison use the published precision, with rounding applied to the displayed result.",
		"Compare both inches of precipitation and precipitation days before choosing a month. Two places can have a similar monthly total and very different frequencies."},
}

func editorialPages(cfg config.Config, site config.SiteConfig, existing []Page, input editorialInput) ([]Page, error) {
	pages := slices.DeleteFunc(existing, func(p Page) bool { return p.PageType == "article" })
	for i := range pages {
		if pages[i].PageType == "home" {
			pages[i].Description = editorCopy[site.ID].intro
		}
		if pages[i].PageType == "hub" {
			pages[i].Description = "Worked comparisons in " + strings.ToLower(pages[i].Title) + " with cited inputs and practical limits."
		}
	}
	blocks := map[string][]string{}
	for id, a := range input.Articles {
		if a.SiteID == site.ID {
			block := input.Report.Complexity[id].Block
			blocks[block] = append(blocks[block], id)
		}
	}
	for block, ids := range blocks {
		assignments, err := Assign(cfg.Experiment.Seed, block, ids)
		if err != nil {
			return nil, err
		}
		for _, assignment := range assignments {
			a := input.Articles[assignment.PageID]
			pages = append(pages, Page{
				ID: a.ID, StableID: a.ID, SiteID: a.SiteID, HubID: a.HubID, PageType: "article",
				Title: a.Title, Description: a.Description, CanonicalPath: a.Path, CanonicalURL: "https://" + site.PublicHostname + a.Path,
				ComplexityTier: input.Report.Complexity[a.ID].Tier, StratumID: assignment.StratumID, AssignmentHash: assignment.AssignmentHash,
				TreatmentID: assignment.TreatmentID, PublicationBatch: cfg.Experiment.PublicationBatch,
				PublishedAt: cfg.Experiment.PlannedPublishedAt, ContentModifiedAt: cfg.Experiment.PlannedPublishedAt,
			})
		}
	}
	return pages, nil
}

func renderEditorialLanding(site config.SiteConfig, page Page, pages []Page, input editorialInput) template.HTML {
	esc := html.EscapeString
	copy := editorCopy[site.ID]
	var b strings.Builder
	if page.PageType != "home" {
		b.WriteString("<p class=\"breadcrumbs\"><a href=\"/\">Home</a></p>")
	}
	fmt.Fprintf(&b, "<h1>%s</h1><p class=\"summary\">%s</p>", esc(page.Title), esc(page.Description))
	switch page.StableID {
	case "home":
		fmt.Fprintf(&b, "<p>%s</p><h2>Topics</h2><ul class=\"grid\">", esc(copy.example))
		for _, hub := range site.Hubs {
			fmt.Fprintf(&b, "<li><a href=\"/topics/%s/\">%s</a></li>", esc(hub.ID), esc(hub.Title))
		}
		b.WriteString("</ul><p><a href=\"/about/\">About this guide</a></p>")
	case "about":
		fmt.Fprintf(&b, "<section><h2>What this guide covers</h2><p>%s</p><p>%s maintains the guide and is responsible for the calculations and source notes. The publication records the state of the cited evidence at a specific date.</p></section><p><a href=\"/methodology/\">How the comparisons work</a></p>", esc(copy.intro), esc(site.Author))
	case "methodology":
		fmt.Fprintf(&b, "<section><h2>How the comparisons are calculated</h2><p>%s</p></section>", esc(copy.method))
		b.WriteString("<section><h2>Publication and observation</h2><p>All articles are published together and held fixed during the 28-day observation window. Additional representations are assigned in balanced groups within each topic. The canonical article and its sources are available to every reader.</p></section>")
	case "sources":
		fmt.Fprintf(&b, "<p>%s</p><h2>Primary sources</h2><ul class=\"sources\">", esc(copy.method))
		seen := map[string]bool{}
		for _, p := range pages {
			if p.SiteID != site.ID {
				continue
			}
			article, ok := input.Articles[p.ID]
			if !ok {
				continue
			}
			for _, ref := range articleSources(article) {
				source := input.Sources[ref.SourceID]
				if !seen[source.ID] {
					renderSourceHTML(&b, source, "")
					seen[source.ID] = true
				}
			}
		}
		b.WriteString("</ul>")
	case "automation-policy":
		b.WriteString("<section><h2>Automated access</h2><p>Use the public canonical pages and follow robots.txt and HTTP rate-limit responses. Where alternate formats are available, the article identifies them. The capabilities document may be fetched without authentication. Compute-for-Content is off.</p></section><section><h2>Request measurement</h2><p>The server records requests for operations and crawler observation. Access to operational records is restricted. The analysis counts requests and verified crawler activity. Individual reading and indexing outcomes cannot be inferred from a delivery.</p></section><p><a href=\"/robots.txt\">Robot directives</a></p>")
	default:
		b.WriteString("<ul class=\"grid\">")
		for _, p := range pages {
			if p.SiteID == site.ID && p.HubID == page.HubID && p.PageType == "article" {
				fmt.Fprintf(&b, "<li><a href=\"%s\">%s</a><p>%s</p></li>", esc(p.CanonicalPath), esc(p.Title), esc(p.Description))
			}
		}
		b.WriteString("</ul>")
	}
	return template.HTML(b.String())
}

func renderEditorialArticle(site config.SiteConfig, page Page, a EditorialArticle, sources map[string]EditorialSource) template.HTML {
	esc := html.EscapeString
	var b strings.Builder
	hubTitle := a.HubID
	for _, hub := range site.Hubs {
		if hub.ID == a.HubID {
			hubTitle = hub.Title
			break
		}
	}
	fmt.Fprintf(&b, "<p class=\"breadcrumbs\"><a href=\"/\">Home</a> / <a href=\"/topics/%s/\">%s</a></p>", esc(a.HubID), esc(hubTitle))
	fmt.Fprintf(&b, "<article class=\"article-body\"><h1>%s</h1><p class=\"summary\" id=\"answer\">%s</p>", esc(a.Title), esc(a.Answer))
	fmt.Fprintf(&b, "<p class=\"meta\">Data snapshot <time datetime=\"%s\">%s</time> · Published <time datetime=\"%s\">%s</time> · <a href=\"/about/\">%s</a></p>", esc(a.Snapshot), esc(a.Snapshot[:10]), esc(page.PublishedAt), esc(page.PublishedAt[:10]), esc(a.Author))
	for _, section := range a.Sections {
		fmt.Fprintf(&b, "<section id=\"%s\"><h2>%s</h2><p>%s</p>", esc(section.ID), esc(section.Title), esc(section.Text))
		if table := section.Table; table != nil {
			fmt.Fprintf(&b, "<div class=\"table-scroll\" role=\"region\" aria-label=\"%s\" tabindex=\"0\"><table><caption>%s</caption><thead><tr>", esc(table.Caption), esc(table.Caption))
			for _, col := range table.Columns {
				fmt.Fprintf(&b, "<th scope=\"col\">%s</th>", esc(col))
			}
			b.WriteString("</tr></thead><tbody>")
			for _, row := range table.Rows {
				b.WriteString("<tr>")
				for i, cell := range row {
					if i == 0 {
						fmt.Fprintf(&b, "<th scope=\"row\">%s</th>", esc(cell))
					} else {
						fmt.Fprintf(&b, "<td>%s</td>", esc(cell))
					}
				}
				b.WriteString("</tr>")
			}
			b.WriteString("</tbody></table></div>")
		}
		b.WriteString("</section>")
	}
	fmt.Fprintf(&b, "<section id=\"limitations\"><h2>Limitations</h2><p>%s</p></section>", esc(a.Limitations))
	b.WriteString("<section id=\"sources\"><h2>Sources</h2><ul class=\"sources\">")
	for _, ref := range articleSources(a) {
		renderSourceHTML(&b, sources[ref.SourceID], ref.Locator)
	}
	b.WriteString("</ul><p><a href=\"/methodology/\">Publication methodology</a></p></section></article>")
	return template.HTML(b.String())
}

func renderSourceHTML(b *strings.Builder, source EditorialSource, locator string) {
	esc := html.EscapeString
	fmt.Fprintf(b, "<li><a href=\"%s\">%s</a> · %s · %s", esc(source.URL), esc(source.Title), esc(source.Publisher), esc(source.Version))
	if locator != "" {
		fmt.Fprintf(b, " · <code>%s</code>", esc(locator))
	}
	fmt.Fprintf(b, "<br>%s · <a href=\"%s\">Source terms</a></li>", esc(source.Attribution), esc(source.TermsURL))
}

func articleSources(article EditorialArticle) []SourceRef {
	refs := []SourceRef{}
	seen := map[SourceRef]bool{}
	for _, claim := range article.Claims {
		for _, ref := range claim.Inputs {
			if !seen[ref] {
				refs = append(refs, ref)
				seen[ref] = true
			}
		}
	}
	sort.Slice(refs, func(i, j int) bool {
		a, b := refs[i], refs[j]
		return a.SourceID+" "+a.Locator < b.SourceID+" "+b.Locator
	})
	return refs
}

type publishedSource struct {
	SourceID    string `json:"sourceId"`
	Locator     string `json:"locator"`
	URL         string `json:"url"`
	Publisher   string `json:"publisher"`
	Title       string `json:"title"`
	Version     string `json:"version"`
	Attribution string `json:"attribution"`
	TermsURL    string `json:"termsUrl"`
}

func publicSources(refs []SourceRef, sources map[string]EditorialSource) []publishedSource {
	result := make([]publishedSource, 0, len(refs))
	for _, ref := range refs {
		s := sources[ref.SourceID]
		result = append(result, publishedSource{s.ID, ref.Locator, s.URL, s.Publisher, s.Title, s.Version, s.Attribution, s.TermsURL})
	}
	return result
}

func renderEditorialFormats(page Page, a EditorialArticle, sources map[string]EditorialSource) map[string][]byte {
	mdEscape := strings.NewReplacer("\\", "\\\\", "|", "\\|", "<", "&lt;", ">", "&gt;")
	var md strings.Builder
	fmt.Fprintf(&md, "# %s\n\n%s\n\nData snapshot: %s  \nCanonical: %s\n\n", a.Title, a.Answer, a.Snapshot, page.CanonicalURL)
	for _, sec := range a.Sections {
		fmt.Fprintf(&md, "## %s\n\n%s\n\n", sec.Title, sec.Text)
		if table := sec.Table; table != nil {
			fmt.Fprintln(&md, table.Caption)
			fmt.Fprintln(&md)
			for _, col := range table.Columns {
				fmt.Fprintf(&md, "| %s ", mdEscape.Replace(col))
			}
			fmt.Fprintln(&md, "|")
			fmt.Fprintln(&md, strings.Repeat("| --- ", len(table.Columns))+"|")
			for _, row := range table.Rows {
				for _, cell := range row {
					fmt.Fprintf(&md, "| %s ", mdEscape.Replace(cell))
				}
				fmt.Fprintln(&md, "|")
			}
			fmt.Fprintln(&md)
		}
	}
	fmt.Fprintf(&md, "## Limitations\n\n%s\n\n## Sources\n\n", a.Limitations)
	refs := publicSources(articleSources(a), sources)
	for _, s := range refs {
		fmt.Fprintf(&md, "- [%s](%s) · %s · %s · %s · %s · [Source terms](%s)\n", s.Title, s.URL, s.Publisher, s.Version, s.Locator, s.Attribution, s.TermsURL)
	}
	data := map[string]any{"schema": "content-representation.v1", "id": a.ID, "canonicalUrl": page.CanonicalURL,
		"title": a.Title, "description": a.Description, "language": a.Language, "question": a.Question, "answer": a.Answer,
		"revision": a.Revision, "contentHash": a.Review.ContentHash, "inputHash": a.Review.InputHash,
		"reviewMethod": a.Review.Method, "asOf": a.Snapshot, "publishedAt": page.PublishedAt,
		"author": a.Author, "sections": a.Sections, "limitations": a.Limitations, "claims": a.Claims, "sources": refs}
	var items []map[string]any
	for _, c := range a.Claims {
		items = append(items, map[string]any{"id": c.ID, "text": c.Text, "context": c.Context, "canonicalUrl": page.CanonicalURL + "#" + c.Anchor,
			"anchor": c.Anchor, "sources": publicSources(c.Inputs, sources), "revision": a.Revision, "contentHash": a.Review.ContentHash,
			"asOf": a.Snapshot})
	}
	evidence := map[string]any{"schema": "evidence.v1", "articleId": page.ID, "canonicalUrl": page.CanonicalURL,
		"items": items, "revision": a.Revision, "contentHash": a.Review.ContentHash,
		"inputHash": a.Review.InputHash, "reviewMethod": a.Review.Method}
	representation, _ := json.MarshalIndent(data, "", "  ")
	evidenceJSON, _ := json.MarshalIndent(evidence, "", "  ")
	return map[string][]byte{"markdown": []byte(md.String()), "json": append(representation, '\n'), "evidence": append(evidenceJSON, '\n')}
}

func machinePaths(id string) map[string]string {
	return map[string]string{"markdown": "machine/" + id + ".md", "json": "machine/" + id + ".json", "evidence": "api/evidence/" + id + ".json"}
}

func writeEditorialArtifacts(root string, page *Page, a EditorialArticle, sources map[string]EditorialSource) error {
	formats := renderEditorialFormats(*page, a, sources)
	for key, path := range machinePaths(page.ID) {
		hash, err := writeArtifact(root, path, formats[key])
		if err != nil {
			return err
		}
		page.Artifacts[key] = hash
	}
	return nil
}
