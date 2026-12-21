package corpus

import (
	"encoding/xml"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var editorialLink = regexp.MustCompile("(?:href|src)=\"([^\"]+)\"")
var editorialAnchor = regexp.MustCompile(" id=\"([^\"]+)\"")

func verifyEditorialLinks(root string, manifest Manifest) error {
	for _, site := range manifest.Sites {
		pages := map[string]string{}
		for _, page := range manifest.Pages {
			if page.SiteID != site.ID {
				continue
			}
			body, err := os.ReadFile(filepath.Join(root, "hosts", site.PublicHostname, fileForCanonical(page.CanonicalPath)))
			if err != nil {
				return err
			}
			pages[page.CanonicalPath] = string(body)
		}
		mapData, err := os.ReadFile(filepath.Join(root, "hosts", site.PublicHostname, "sitemaps/content-0001.xml"))
		if err != nil {
			return err
		}
		var sitemap urlSet
		if err := xml.Unmarshal(mapData, &sitemap); err != nil {
			return err
		}
		if len(sitemap.URLs) != len(pages) {
			return fmt.Errorf("sitemap cardinality differs for %s", site.ID)
		}
		sitemapSeen := map[string]bool{}
		for _, item := range sitemap.URLs {
			address, err := url.Parse(item.Loc)
			if err != nil || address.Host != site.PublicHostname || address.Scheme != "https" ||
				pages[address.Path] == "" || sitemapSeen[address.Path] {
				return fmt.Errorf("unexpected sitemap URL: %s", item.Loc)
			}
			sitemapSeen[address.Path] = true
		}
		links := map[string][]string{}
		for path, body := range pages {
			for _, match := range editorialLink.FindAllStringSubmatch(body, -1) {
				target, err := url.Parse(html.UnescapeString(match[1]))
				if err != nil {
					return fmt.Errorf("invalid HTML link on %s%s: %s", site.PublicHostname, path, match[1])
				}
				if target.Host != "" && target.Host != site.PublicHostname && target.Host != site.AgentHostname {
					continue
				}
				dest := target.Path
				if dest == "" {
					dest = path
				}
				if dest[0] != '/' {
					return fmt.Errorf("non-root-relative link on %s%s: %s", site.PublicHostname, path, dest)
				}
				if target.Host != site.AgentHostname && pages[dest] != "" {
					if target.Fragment != "" && !slices.ContainsFunc(editorialAnchor.FindAllStringSubmatch(pages[dest], -1), func(m []string) bool { return m[1] == target.Fragment }) {
						return fmt.Errorf("missing anchor %s on %s%s", target.Fragment, site.PublicHostname, dest)
					}
					links[path] = append(links[path], dest)
					continue
				}
				host := site.PublicHostname
				if target.Host == site.AgentHostname {
					host = site.AgentHostname
				}
				relative := strings.TrimPrefix(dest, "/")
				if !filepath.IsLocal(relative) {
					return fmt.Errorf("invalid artifact link %s", dest)
				}
				if _, err := os.Stat(filepath.Join(root, "hosts", host, relative)); err != nil {
					return fmt.Errorf("broken link on %s%s to %s: %w", site.PublicHostname, path, dest, err)
				}
			}
		}
		pending := []string{"/"}
		seen := map[string]bool{}
		for len(pending) > 0 {
			path := pending[0]
			pending = pending[1:]
			if seen[path] {
				continue
			}
			seen[path] = true
			pending = append(pending, links[path]...)
		}
		if len(seen) != len(pages) {
			return fmt.Errorf("only %d of %d pages reachable on %s", len(seen), len(pages), site.ID)
		}
	}
	return nil
}
