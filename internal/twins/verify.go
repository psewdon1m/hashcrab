package twins

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/hashcrab/hashcrab/internal/config"
)

var links = regexp.MustCompile(`(?:href|src)="([^"]+)"`)
var anchorID = regexp.MustCompile(`\bid="([^"]+)"`)

type Verification struct {
	Manifest      string `json:"manifestHash"`
	Plan          string `json:"planSha256"`
	HTML          int    `json:"html"`
	Articles      int    `json:"articleInstances"`
	SourceRecords int    `json:"sourceRecords"`
	Formats       int    `json:"machineRepresentations"`
	Bodies        int    `json:"identicalBodies"`
	ArticleBodies int    `json:"identicalArticles"`
	Fragments     int    `json:"fragments"`
	Routes        int    `json:"routes"`
}

func Verify(cfg config.Config, root string) (Verification, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Verification{}, err
	}
	m, err := ReadManifest(root)
	if err != nil {
		return Verification{}, err
	}
	plan, _, err := ReadPlan(cfg.Twins.Plan)
	if err != nil {
		return Verification{}, err
	}
	roles, err := cfg.HostRoles()
	if err != nil {
		return Verification{}, err
	}
	if cfg.Experiment.Seed != plan.Seed || !reflect.DeepEqual(m.Pairs, plan.Pairs) || !reflect.DeepEqual(m.Support, plan.Support) || !reflect.DeepEqual(m.Hosts, roles) ||
		m.SourceManifestHash != plan.SourceManifestHash || m.Experiment != cfg.Experiment.ID || m.Snapshot != cfg.Experiment.SnapshotVersion || m.Published != cfg.Experiment.PlannedPublishedAt || !slices.Equal(m.LegacyRoutes, cfg.Twins.LegacyRoutes) {
		return Verification{}, errors.New("manifest does not match profile or approved plan")
	}
	files, err := inventory(root)
	if err != nil {
		return Verification{}, err
	}
	if !maps.Equal(files, m.Files) {
		return Verification{}, errors.New("release inventory mismatch")
	}
	c, err := ReadCatalog(root, m)
	if err != nil {
		return Verification{}, err
	}
	out := Verification{Manifest: m.Hash, Plan: m.PlanHash, Fragments: len(c.Fragments), Routes: len(m.Routes)}
	ids := map[string]Page{}
	srcs := map[string]bool{}
	routeByURL := map[string]Route{}
	routeFile := map[string]bool{}
	rolesByHost := map[string]config.HostRole{}
	for _, role := range roles {
		rolesByHost[role.Host] = role
	}
	for _, p := range m.Pages {
		ids[p.ID] = p
	}
	for _, r := range m.Routes {
		role, ok := rolesByHost[r.Host]
		u := "https://" + r.Host + r.Path
		prefix := "hosts/" + r.Host + "/"
		if !ok || r.Site != role.SiteID || r.File == "" || !strings.HasPrefix(r.File, prefix) || !filepath.IsLocal(r.File) || routeByURL[u].Host != "" || routeFile[r.File] || files[r.File] == "" || strings.ContainsAny(r.Path, "?#%\r\n") {
			return Verification{}, fmt.Errorf("invalid route for %s", u)
		}
		if r.Size != 0 {
			info, err := os.Stat(filepath.Join(root, r.File))
			if err != nil || int64(r.Size) != info.Size() {
				return Verification{}, fmt.Errorf("route size mismatch for %s", u)
			}
		}
		if role.Variant == "v0" && !slices.Contains([]string{"robots", "asset", "content_html"}, r.Class) {
			return Verification{}, errors.New("V0 route exceeds minimum profile")
		}
		if role.Role == "control" || role.Role == "agent" && (r.Class != "c4c_manifest" || r.Format != "json" ||
			(r.Path != "/.well-known/c4c.json" && r.Path != "/capabilities.json")) {
			return Verification{}, errors.New("restricted role contains public content")
		}
		if r.Page != "" {
			p, ok := ids[r.Page]
			if !ok || p.Host != r.Host {
				return Verification{}, errors.New("representation page routing mismatch")
			}
			format := r.Format
			if format == "json" && r.Class == "content_evidence" {
				format = "evidence"
			}
			if p.Files[format] != files[r.File] {
				return Verification{}, errors.New("representation inventory hash mismatch")
			}
		}
		routeByURL[u] = r
		routeFile[r.File] = true
		if r.Format == "xml" {
			raw, e := os.ReadFile(filepath.Join(root, r.File))
			if e != nil {
				return Verification{}, e
			}
			var doc struct {
				URL []struct {
					Location string `xml:"loc"`
				} `xml:"url"`
				Item []struct {
					Link string `xml:"link"`
				} `xml:"channel>item"`
				Sitemap []struct {
					Location string `xml:"loc"`
				} `xml:"sitemap"`
			}
			if err = xml.Unmarshal(raw, &doc); err != nil {
				return Verification{}, err
			}
			switch r.Path {
			case "/sitemap.xml":
				unique := map[string]bool{}
				for _, v := range doc.URL {
					if unique[v.Location] || !strings.HasPrefix(v.Location, "https://"+r.Host+"/") {
						return Verification{}, errors.New("invalid sitemap URL")
					}
					unique[v.Location] = true
				}
				if len(unique) != 81 {
					return Verification{}, errors.New("invalid sitemap count")
				}
			case "/sitemap-index.xml":
				if len(doc.Sitemap) != 1 || doc.Sitemap[0].Location != "https://"+r.Host+"/sitemap.xml" {
					return Verification{}, errors.New("invalid sitemap index")
				}
			case feedPath:
				unique := map[string]bool{}
				for _, v := range doc.Item {
					if unique[v.Link] || !strings.HasPrefix(v.Link, "https://"+r.Host+"/articles/") {
						return Verification{}, errors.New("invalid feed URL")
					}
					unique[v.Link] = true
				}
				if len(unique) != 72 {
					return Verification{}, errors.New("invalid feed count")
				}
			}
		}
	}
	for file := range files {
		if strings.HasPrefix(file, "hosts/") && !routeFile[file] {
			return Verification{}, fmt.Errorf("undeclared public release file %s", file)
		}
	}
	bodies := map[string][]byte{}
	anchors := map[string]map[string]bool{}
	for _, p := range m.Pages {
		r := routeByURL[p.URL()]
		if r.Page != p.ID || r.Class != "content_html" || p.Files["html"] != files[r.File] {
			return Verification{}, fmt.Errorf("HTML route mismatch %s", p.ID)
		}
		raw, err := os.ReadFile(filepath.Join(root, r.File))
		if err != nil {
			return Verification{}, err
		}
		body := bodyPattern.Find(raw)
		if len(body) == 0 || Digest(body) != p.BodyHash {
			return Verification{}, fmt.Errorf("body differs from manifest for %s", p.ID)
		}
		bodies[p.ID] = body
		out.HTML++
		out.Formats += len(p.Files) - 1
		if p.Kind == "article" {
			article := articlePattern.Find(body)
			if len(article) == 0 || Digest(article) != p.ArticleHash {
				return Verification{}, fmt.Errorf("article differs from manifest for %s", p.ID)
			}
			out.Articles++
			srcs[p.SourceID] = true
		}
		if p.Variant == "v0" {
			head, _, ok := bytes.Cut(raw, body)
			want := fmt.Sprintf("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>%s</title><link rel=\"stylesheet\" href=\"/assets/site.css\"></head>", html.EscapeString(p.Title))
			if !ok || string(head) != want {
				return Verification{}, fmt.Errorf("unexpected V0 head for %s", p.ID)
			}
		}
		anchors[p.ID] = map[string]bool{}
		for _, match := range anchorID.FindAllSubmatch(body, -1) {
			anchors[p.ID][string(match[1])] = true
		}
		for _, match := range links.FindAllSubmatch(raw, -1) {
			link := html.UnescapeString(string(match[1]))
			if strings.HasPrefix(link, "/") && !strings.HasPrefix(link, "//") {
				path, _, _ := strings.Cut(link, "#")
				if routeByURL["https://"+p.Host+path].File == "" {
					return Verification{}, fmt.Errorf("broken local link %s from %s", link, p.ID)
				}
			}
			if p.Variant != "" {
				for _, role := range roles {
					if role.Variant != "" && role.Variant != p.Variant && strings.HasPrefix(link, "https://"+role.Host+"/") {
						return Verification{}, fmt.Errorf("cross-link at %s", p.ID)
					}
				}
			}
		}
	}
	edition := map[string]string{}
	for _, role := range roles {
		if role.Variant != "" {
			edition[role.Variant] = "https://" + role.Host + "/"
		}
	}
	for _, p := range m.Pages {
		if p.Path != "/about/" || p.Variant != "" {
			continue
		}
		linkA := []byte(`<a href="` + edition["v1"] + `">A</a>`)
		linkB := []byte(`<a href="` + edition["v0"] + `">B</a>`)
		body := bodies[p.ID]
		a, b := bytes.Index(body, linkA), bytes.Index(body, linkB)
		if a < 0 || b < 0 || bytes.Count(body, linkA) != 1 || bytes.Count(body, linkB) != 1 || p.SiteID == "site-a" && a > b || p.SiteID == "site-b" && b > a {
			return Verification{}, fmt.Errorf("invalid donor links for %s", p.ID)
		}
	}
	if len(srcs) != 216 {
		return Verification{}, errors.New("invalid number of source articles")
	}
	out.SourceRecords = len(srcs)
	for _, row := range append(slices.Clone(plan.Pairs), plan.Support...) {
		if !bytes.Equal(bodies[row.V1ID], bodies[row.V0ID]) {
			return Verification{}, fmt.Errorf("body differs for pair %s", row.SourceID)
		}
		out.Bodies++
		if row.Kind == "article" {
			if m.Published == plan.FixturePublishedAt && ids[row.V1ID].ArticleHash != row.ArticleHash {
				return Verification{}, fmt.Errorf("article fixture mismatch for %s", row.SourceID)
			}
			out.ArticleBodies++
		}
	}
	fragments := map[string]Fragment{}
	for _, f := range c.Fragments {
		p := ids[f.PageID]
		if p.Variant != "v1" || p.Kind != "article" || f.SourceID != p.SourceID || f.Revision != p.Revision || f.RecordHash != p.RecordHash ||
			f.URL != p.URL()+"#"+f.Anchor || !anchors[f.PageID][f.Anchor] || fragments[f.ID].ID != "" || len(f.References) == 0 {
			return Verification{}, fmt.Errorf("invalid catalog fragment %s", f.ID)
		}
		fragments[f.ID] = f
	}
	pub := map[string]bool{}
	for _, a := range c.Publications {
		p := ids[a.ID]
		if pub[a.ID] || p.Variant != "v1" || p.Kind != "article" || a.URL != p.URL() || a.SourceID != p.SourceID || a.Revision != p.Revision || a.RecordHash != p.RecordHash {
			return Verification{}, fmt.Errorf("invalid catalog publication %s", a.ID)
		}
		pub[a.ID] = true
		for _, f := range a.Fragments {
			if fragments[f].PageID != a.ID {
				return Verification{}, fmt.Errorf("invalid catalog reference %s", f)
			}
		}
	}
	llms := routeByURL["https://"+c.Host+"/llms.txt"]
	raw, err := os.ReadFile(filepath.Join(root, llms.File))
	if err != nil || len(raw) == 0 {
		return Verification{}, errors.New("missing V1 llms.txt")
	}
	for _, p := range m.Pages {
		if p.Variant == "v1" && (p.Kind == "hub" || p.Kind == "article" || p.Kind == "trust") {
			target := []byte("(" + p.URL() + ")")
			if bytes.Count(raw, target) != 1 {
				return Verification{}, fmt.Errorf("missing or duplicate llms.txt link for %s", p.ID)
			}
		}
		if p.Variant == "v1" && p.Kind == "article" && (strings.TrimSpace(p.Description) == "" || p.Description == p.Title) {
			return Verification{}, fmt.Errorf("article requires an independent description for %s", p.ID)
		}
		if p.Variant == "v0" && bytes.Contains(raw, []byte("https://"+p.Host+"/")) {
			return Verification{}, errors.New("llms.txt includes a V0 address")
		}
	}
	return out, nil
}
