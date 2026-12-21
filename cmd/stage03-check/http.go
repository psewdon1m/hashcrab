package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/corpus"
)

type httpResult struct {
	Snapshot           string                `json:"snapshot"`
	Nginx              string                `json:"nginx"`
	PagesAndFormats    int                   `json:"pagesAndFormats"`
	ForbiddenBase      int                   `json:"forbiddenBase"`
	AgentFiles         int                   `json:"agentFiles"`
	SupportFiles       int                   `json:"supportFiles"`
	CanonicalRedirects int                   `json:"canonicalRedirects"`
	MatchedEdgeRecords int                   `json:"matchedEdgeRecords"`
	Examples           map[string]edgeRecord `json:"sanitizedExamples"`
}

type edgeRecord struct {
	Hostname       string `json:"hostname"`
	Path           string `json:"path"`
	Site           string `json:"siteId"`
	Experiment     string `json:"experimentId"`
	Page           string `json:"pageId"`
	Treatment      string `json:"treatmentId"`
	Class          string `json:"routeClass"`
	Representation string `json:"representation"`
	Snapshot       string `json:"contentSnapshotVersion"`
	Status         int    `json:"status"`
}

type route struct {
	edgeRecord
	MIME string
	Hash string
}

func probeEdge(out, root, image, controlHost string) (result httpResult, returned error) {
	manifest, err := corpus.ReadManifest(filepath.Join(root, "corpus-manifest.json"))
	if err != nil {
		return result, err
	}
	result.Snapshot = manifest.SnapshotVersion
	result.Examples = map[string]edgeRecord{}
	temp, err := os.MkdirTemp("", "hashcrab-nginx-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(temp)
	conf, err := testConfig(manifest, controlHost)
	if err != nil {
		return result, err
	}
	if err = os.WriteFile(filepath.Join(temp, "nginx.conf"), []byte(conf), 0o644); err != nil {
		return result, err
	}
	logPath := filepath.Join(temp, "edge.jsonl")
	if err = os.WriteFile(logPath, nil, 0o666); err != nil {
		return result, err
	}
	b, err := output("", "docker", "run", "--pull", "never", "--rm", "-d", "-p", "127.0.0.1::8080",
		"--mount", "type=bind,source="+temp+",target=/probe",
		"--mount", "type=bind,source="+root+",target=/release,readonly",
		"--entrypoint", "nginx", image, "-c", "/probe/nginx.conf", "-g", "daemon off;")
	if err != nil {
		return result, err
	}
	id := strings.TrimSpace(string(b))
	defer func() {
		if returned != nil {
			info, _ := output("", "docker", "logs", id)
			if len(info) > 0 {
				fmt.Fprintf(os.Stderr, "%s\n", info)
			}
		}
		_ = command("", "docker", "stop", "--time", "2", id)
	}()
	version, err := output("", "docker", "exec", id, "nginx", "-v")
	if err != nil {
		return result, err
	}
	result.Nginx = strings.TrimSpace(string(version))
	port, err := output("", "docker", "port", id, "8080/tcp")
	if err != nil {
		return result, err
	}
	addr := strings.TrimSpace(string(port))
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	if err = awaitTCP(addr); err != nil {
		return result, err
	}
	routes := publicRoutes(manifest)
	for _, item := range routes {
		if err = verifyHTTP(client, addr, item); err != nil {
			return result, err
		}
		switch {
		case item.Status == 404:
			result.ForbiddenBase++
		case item.Class == "c4c_manifest":
			result.AgentFiles++
		case strings.HasPrefix(item.Class, "content_") || item.Class == "evidence_api":
			result.PagesAndFormats++
		default:
			result.SupportFiles++
		}
	}
	for _, site := range manifest.Sites {
		request, err := http.NewRequest("GET", "http://"+addr+"/index.html", nil)
		if err != nil {
			return result, err
		}
		request.Host = site.PublicHostname
		response, err := client.Do(request)
		if err != nil {
			return result, err
		}
		location, locationErr := response.Location()
		response.Body.Close()
		if response.StatusCode != http.StatusPermanentRedirect || locationErr != nil || location.Path != "/" {
			return result, fmt.Errorf("direct index on %s does not redirect to the canonical URL", site.PublicHostname)
		}
		result.CanonicalRedirects++
	}
	rows, err := awaitEdgeLog(logPath, routes)
	if err != nil {
		return result, err
	}
	for _, item := range routes {
		got := rows[item.Hostname+item.Path]
		if item.edgeRecord != got {
			return result, fmt.Errorf("edge mismatch for %s%s: got %+v, want %+v", item.Hostname, item.Path, got, item.edgeRecord)
		}
		result.MatchedEdgeRecords++
		if item.Status == 200 {
			key := item.Class
			if item.Class == "c4c_manifest" {
				key = item.Path
			}
			if existing, ok := result.Examples[key]; !ok || existing.Treatment == "" && item.Treatment != "" {
				result.Examples[key] = got
			}
		}
	}
	if err = writeJSON(filepath.Join(out, "edge-"+manifest.SnapshotVersion+".json"), result); err != nil {
		return result, err
	}
	return result, nil
}

func testConfig(manifest corpus.Manifest, controlHost string) (string, error) {
	raw, err := os.ReadFile("deploy/nginx/hashcrab.conf")
	if err != nil {
		return "", err
	}
	s := string(raw)
	var public, agents []string
	for _, site := range manifest.Sites {
		public = append(public, site.PublicHostname)
		agents = append(agents, site.AgentHostname)
	}
	hosts := strings.Join(append(slices.Clone(public), agents...), " ") + " " + controlHost
	lines := strings.Split(strings.NewReplacer(
		"/srv/hashcrab/release", "/release",
		"include /etc/hashcrab/internal-origin-map.conf;",
		"map $host $hashcrab_traffic_origin { default external; }\nmap $host $hashcrab_origin_reason { default public_edge; }",
		"/var/log/nginx/hashcrab-edge.jsonl", "/probe/edge.jsonl",
		"access_log /var/log/nginx/hashcrab-control-access.log;", "access_log off;",
		"listen 443 ssl;", "listen 8080;",
		"__PUBLIC_HOSTS__", strings.Join(public, " "),
		"__AGENT_HOSTS__", strings.Join(agents, " "),
		"__ALL_HOSTS__", hosts, "__CONTROL_HOST__", controlHost,
	).Replace(s), "\n")
	var stripped []string
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "ssl_") || strings.HasPrefix(trim, "listen [::]") ||
			strings.HasPrefix(trim, "http2 ") || strings.Contains(trim, "snippets/hashcrab-tls.conf") ||
			strings.Contains(trim, "/run/hashcrab/safety/") {
			continue
		}
		stripped = append(stripped, line)
	}
	// Docker is solely a loopback-bound test instance. Use one worker for ordered log evidence.
	preamble := "user root;\nworker_processes 1;\npid /tmp/hashcrab-nginx.pid;\nerror_log /dev/stderr warn;\nevents { worker_connections 256; }\nhttp {\ninclude /etc/nginx/mime.types;\ndefault_type application/octet-stream;\n"
	return preamble + strings.Join(stripped, "\n") + "\n}\n", nil
}

func publicRoutes(manifest corpus.Manifest) []route {
	hostBySite := map[string]string{}
	for _, site := range manifest.Sites {
		hostBySite[site.ID] = site.PublicHostname
	}
	makeRoute := func(host, path, site, experiment, page, treatment, class, representation, mime, hash string, status int) route {
		return route{edgeRecord{host, path, site, experiment, page, treatment, class, representation, manifest.SnapshotVersion, status}, mime, hash}
	}
	var routes []route
	for _, page := range manifest.Pages {
		host := hostBySite[page.SiteID]
		experiment := ""
		if page.TreatmentID != "" {
			experiment = manifest.ExperimentID
		}
		routes = append(routes, makeRoute(host, page.CanonicalPath, page.SiteID, experiment, page.ID, page.TreatmentID, "content_html", "html", "text/html", page.CanonicalHash, 200))
		if page.PageType != "article" {
			continue
		}
		for _, f := range []struct{ format, path, class, rep, typ string }{
			{"markdown", "/machine/" + page.ID + ".md", "content_markdown", "markdown", "text/markdown"},
			{"json", "/machine/" + page.ID + ".json", "content_json", "json", "application/json"},
			{"evidence", "/api/evidence/" + page.ID + ".json", "evidence_api", "json", "application/json"},
		} {
			if page.TreatmentID == "base" {
				routes = append(routes, makeRoute(host, f.path, page.SiteID, "", "", "", "unknown", "other", "", "", 404))
			} else {
				routes = append(routes, makeRoute(host, f.path, page.SiteID, experiment, page.ID, page.TreatmentID, f.class, f.rep, f.typ, page.Artifacts[f.format], 200))
			}
		}
	}
	for _, site := range manifest.Sites {
		for _, f := range []struct{ path, class, rep, typ string }{
			{"/robots.txt", "discovery_robots", "text", "text/plain"},
			{"/feed.xml", "discovery_feed", "xml", "text/xml"},
			{"/sitemap-index.xml", "discovery_sitemap", "xml", "text/xml"},
			{"/sitemaps/content-0001.xml", "discovery_sitemap", "xml", "text/xml"},
			{"/assets/site.css", "asset", "css", "text/css"},
			{"/assets/cover.svg", "asset", "svg", "image/svg+xml"},
		} {
			routes = append(routes, makeRoute(site.PublicHostname, f.path, site.ID, "", "", "", f.class, f.rep, f.typ, "", 200))
		}
		for _, p := range []string{"/.well-known/c4c.json", "/capabilities.json"} {
			routes = append(routes, makeRoute(site.AgentHostname, p, site.ID, manifest.ExperimentID, "", "", "c4c_manifest", "json", "application/json", "", 200))
		}
	}
	return routes
}

func awaitTCP(addr string) error {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			return conn.Close()
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("Nginx did not listen on %s", addr)
}

func verifyHTTP(client *http.Client, addr string, r route) error {
	req, err := http.NewRequest("GET", "http://"+addr+r.Path, nil)
	if err != nil {
		return err
	}
	req.Host = r.Hostname
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode != r.Status {
		return fmt.Errorf("%s%s returned %d, expected %d", r.Hostname, r.Path, response.StatusCode, r.Status)
	}
	if r.MIME != "" {
		mt, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if mt != r.MIME {
			return fmt.Errorf("%s%s served %q, expected %q", r.Hostname, r.Path, mt, r.MIME)
		}
	}
	if r.Hash != "" {
		digest := sha256.Sum256(body)
		if hex.EncodeToString(digest[:]) != r.Hash {
			return fmt.Errorf("%s%s content hash differs", r.Hostname, r.Path)
		}
	}
	if r.Class == "c4c_manifest" {
		var doc struct {
			Mode          string
			EligiblePages []struct {
				ID string `json:"pageId"`
			} `json:"eligiblePages"`
		}
		if err = json.Unmarshal(body, &doc); err != nil || doc.Mode != "OFF" {
			return fmt.Errorf("invalid agent document %s%s", r.Hostname, r.Path)
		}
		if strings.HasSuffix(r.Path, "/c4c.json") && len(doc.EligiblePages) != 24 {
			return fmt.Errorf("unexpected Gateway page count for %s", r.Hostname)
		}
	}
	return nil
}

func awaitEdgeLog(path string, want []route) (map[string]edgeRecord, error) {
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(file)
		rows := map[string]edgeRecord{}
		for scanner.Scan() {
			var row edgeRecord
			if err = json.Unmarshal(scanner.Bytes(), &row); err != nil {
				break
			}
			rows[row.Hostname+row.Path] = row
		}
		scanErr := scanner.Err()
		file.Close()
		if scanErr != nil {
			return nil, scanErr
		}
		if len(rows) >= len(want) {
			return rows, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil, fmt.Errorf("timed out waiting for %d edge records", len(want))
}
