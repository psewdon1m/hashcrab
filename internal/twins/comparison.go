package twins

import (
	"bytes"
	"encoding/json"
	"errors"
	"html"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashcrab/hashcrab/internal/config"
)

type ReleaseComparison struct {
	Schema             string          `json:"schema"`
	Previous           string          `json:"previousManifest"`
	Candidate          string          `json:"candidateManifest"`
	MCPProtocol        string          `json:"mcpProtocol"`
	Hosts              []HostChanges   `json:"hosts"`
	AllowedDifferences json.RawMessage `json:"allowedTwinDifferences"`
	Approval           string          `json:"approvalSha256"`
}

type HostChanges struct {
	Host    string        `json:"host"`
	Changes []RouteChange `json:"changes"`
}

type RouteChange struct {
	Path   string        `json:"path"`
	Before *RouteProfile `json:"before,omitempty"`
	After  *RouteProfile `json:"after,omitempty"`
}

type RouteProfile struct {
	Status     int      `json:"status"`
	Canonical  string   `json:"canonical,omitempty"`
	Visibility string   `json:"visibility"`
	Format     string   `json:"representation,omitempty"`
	SHA256     string   `json:"sha256,omitempty"`
	Schema     string   `json:"dataSchema,omitempty"`
	Links      []string `json:"links,omitempty"`
	Robots     string   `json:"robots,omitempty"`
}

// CompareReleases compares verified public contracts and binds decisions to both manifest hashes.
func CompareReleases(cfg config.Config, current, candidate string) (ReleaseComparison, error) {
	if _, err := Verify(cfg, candidate); err != nil {
		return ReleaseComparison{}, err
	}
	prev, err := ReadManifest(current)
	if err != nil {
		return ReleaseComparison{}, err
	}
	current, err = filepath.EvalSymlinks(current)
	if err != nil {
		return ReleaseComparison{}, err
	}
	inv, err := inventory(current)
	if err != nil {
		return ReleaseComparison{}, err
	}
	if !maps.Equal(inv, prev.Files) {
		return ReleaseComparison{}, errors.New("active release inventory does not match its manifest")
	}
	next, err := ReadManifest(candidate)
	if err != nil {
		return ReleaseComparison{}, err
	}
	result := ReleaseComparison{Schema: "twins-release-comparison.v1", Previous: prev.Hash, Candidate: next.Hash, MCPProtocol: MCPVersion}
	result.AllowedDifferences, err = os.ReadFile(filepath.Join(candidate, "pair-differences.json"))
	if err != nil {
		return ReleaseComparison{}, err
	}
	oldRoutes, newRoutes := comparisonRoutes(prev), comparisonRoutes(next)
	hosts := map[string]bool{}
	for host := range oldRoutes {
		hosts[host] = true
	}
	for host := range newRoutes {
		hosts[host] = true
	}
	for _, host := range slices.Sorted(maps.Keys(hosts)) {
		change := HostChanges{Host: host, Changes: []RouteChange{}}
		allPaths := map[string]bool{}
		for path := range oldRoutes[host] {
			allPaths[path] = true
		}
		for path := range newRoutes[host] {
			allPaths[path] = true
		}
		for _, path := range slices.Sorted(maps.Keys(allPaths)) {
			old, was := oldRoutes[host][path]
			route, exists := newRoutes[host][path]
			if was == exists && old == route && prev.Files[old.File] == next.Files[route.File] {
				continue
			}
			diff := RouteChange{Path: path}
			if was {
				diff.Before, err = publicationProfile(current, prev, old)
				if err != nil {
					return ReleaseComparison{}, err
				}
			}
			if exists {
				diff.After, err = publicationProfile(candidate, next, route)
				if err != nil {
					return ReleaseComparison{}, err
				}
			}
			change.Changes = append(change.Changes, diff)
		}
		result.Hosts = append(result.Hosts, change)
	}
	raw, err := canonicalJSON(result)
	if err != nil {
		return ReleaseComparison{}, err
	}
	result.Approval = Digest(raw)
	return result, nil
}

type comparisonRoute struct {
	Route
	Status     int
	Visibility string
}

func comparisonRoutes(m Manifest) map[string]map[string]comparisonRoute {
	out := map[string]map[string]comparisonRoute{}
	for _, role := range m.Hosts {
		out[role.Host] = map[string]comparisonRoute{}
	}
	for _, route := range m.Routes {
		visibility := "public"
		if route.Class == "public_openapi" {
			visibility = "noindex"
		}
		out[route.Host][route.Path] = comparisonRoute{route, 200, visibility}
		if route.Class == "content_html" {
			paths := []string{route.Path + "index.html"}
			if route.Path != "/" {
				paths = append(paths, strings.TrimSuffix(route.Path, "/"))
			}
			for _, from := range paths {
				out[route.Host][from] = comparisonRoute{Route: Route{Canonical: route.Path}, Status: 308, Visibility: "public"}
			}
		}
	}
	for _, role := range m.Hosts {
		if role.Role == "control" {
			out[role.Host]["/*"] = comparisonRoute{Status: 401, Visibility: "authenticated"}
		}
		if role.Variant == "v1" {
			out[role.Host]["/mcp"] = comparisonRoute{Route: Route{Format: "json"}, Status: 405, Visibility: "noindex"}
			out[role.Host]["/api/public/v1/search"] = comparisonRoute{Route: Route{Format: "json"}, Status: 200, Visibility: "noindex"}
			out[role.Host]["/api/public/v1/evidence/{evidenceId}"] = comparisonRoute{Route: Route{Format: "json"}, Status: 200, Visibility: "noindex"}
		}
		if role.Variant == "" {
			continue
		}
		for _, old := range m.LegacyRoutes {
			status := 410
			if old.TargetPath != "" {
				status = 308
			}
			for _, from := range []string{old.PreviousPath, strings.TrimSuffix(old.PreviousPath, "/"), old.PreviousPath + "index.html"} {
				out[role.Host][from] = comparisonRoute{Route: Route{Canonical: old.TargetPath}, Status: status, Visibility: "public"}
			}
			if role.Variant == "v1" && old.PreviousID != "" {
				for _, format := range []string{"markdown", "json", "evidence"} {
					from, _, _ := machineRoute(old.PreviousID, format)
					out[role.Host][from] = comparisonRoute{Route: Route{Format: "json"}, Status: 410, Visibility: "noindex"}
				}
			}
		}
	}
	return out
}

func publicationProfile(root string, m Manifest, route comparisonRoute) (*RouteProfile, error) {
	p := &RouteProfile{Status: route.Status, Canonical: route.Canonical, Visibility: route.Visibility, Format: route.Format, SHA256: m.Files[route.File]}
	if route.File == "" {
		return p, nil
	}
	raw, err := os.ReadFile(filepath.Join(root, route.File))
	if err != nil {
		return nil, err
	}
	if route.Format == "html" {
		if bytes.Contains(raw, []byte(`name="robots" content="noindex`)) {
			p.Visibility = "noindex"
		}
		for _, match := range links.FindAllSubmatch(raw, -1) {
			p.Links = append(p.Links, html.UnescapeString(string(match[1])))
		}
	}
	if route.Class == "robots" {
		p.Robots = string(raw)
	}
	if route.Format == "json" || route.Format == "evidence" {
		var doc struct {
			Schema  string `json:"schema"`
			OpenAPI string `json:"openapi"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			p.Schema = doc.Schema
			if doc.OpenAPI != "" {
				p.Schema = "openapi:" + doc.OpenAPI
			}
		}
	}
	return p, nil
}
