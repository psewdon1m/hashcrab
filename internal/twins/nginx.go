package twins

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/events"
)

var safeNginxPath = regexp.MustCompile(`^/[a-zA-Z0-9_./-]+$`)
var safeNginxRoute = regexp.MustCompile(`^/[a-zA-Z0-9_.\/-]*$`)
var edgeGeneration = regexp.MustCompile(`^[a-f0-9]{32}$`)
var mimeTypes = map[string]string{"html": "text/html", "json": "application/json", "evidence": "application/json", "markdown": "text/markdown", "text": "text/plain", "xml": "application/xml", "css": "text/css", "svg": "image/svg+xml"}

func Nginx(cfg config.Config, root, documentRoot, cert, key string, port int) ([]byte, error) {
	return NginxWithIndexKey(cfg, root, documentRoot, cert, key, port, "")
}

func NginxWithIndexKey(cfg config.Config, root, documentRoot, cert, key string, port int, indexKeyFile string) ([]byte, error) {
	return NginxWithLogs(cfg, root, documentRoot, cert, key, port, indexKeyFile, "/var/log/nginx/twins-access.ndjson", "/var/log/nginx/twins-ops.ndjson")
}

func OperationsLogPath(rawLog string) string {
	return path.Join(path.Dir(rawLog), "twins-operations.ndjson")
}

func NginxWithLogs(cfg config.Config, root, documentRoot, cert, key string, port int, indexKeyFile, rawLog, opsLog string) ([]byte, error) {
	return NginxWithMountedKey(cfg, root, documentRoot, cert, key, port, indexKeyFile, indexKeyFile, rawLog, opsLog)
}

func NginxWithMountedKey(cfg config.Config, root, documentRoot, cert, key string, port int, indexKeyFile, indexKeyMount, rawLog, opsLog string) ([]byte, error) {
	return nginxConfig(cfg, root, documentRoot, cert, key, port, indexKeyFile, indexKeyMount, rawLog, opsLog, NginxHostOptions{})
}

type NginxHostOptions struct {
	CertificateDir string
	ReaderSocket   string
	HTTPInclude    bool
	PublicGate     string
	Generation     string
	IndexKeyFile   string
	IndexKeyMount  string
}

func NginxForHost(cfg config.Config, root, documentRoot string, port int, rawLog, opsLog string, host NginxHostOptions) ([]byte, error) {
	if !safeNginxPath.MatchString(host.CertificateDir) || !safeNginxPath.MatchString(host.ReaderSocket) ||
		host.PublicGate != "" && !safeNginxPath.MatchString(host.PublicGate) {
		return nil, fmt.Errorf("unsafe per-host certificate or Unix socket path")
	}
	if host.Generation != "" && !edgeGeneration.MatchString(host.Generation) {
		return nil, fmt.Errorf("invalid host edge generation")
	}
	if host.IndexKeyFile != "" && host.PublicGate == "" {
		return nil, fmt.Errorf("host IndexNow ownership requires a public gate")
	}
	return nginxConfig(cfg, root, documentRoot, "", "", port, host.IndexKeyFile, host.IndexKeyMount, rawLog, opsLog, host)
}

func nginxConfig(cfg config.Config, root, documentRoot, cert, key string, port int, indexKeyFile, indexKeyMount, rawLog, opsLog string, host NginxHostOptions) ([]byte, error) {
	if port < 1 || port > 65535 || !safeNginxPath.MatchString(documentRoot) || host.CertificateDir == "" && (!safeNginxPath.MatchString(cert) || !safeNginxPath.MatchString(key)) {
		return nil, fmt.Errorf("invalid Nginx paths or port")
	}
	if !safeNginxPath.MatchString(rawLog) || !safeNginxPath.MatchString(opsLog) || path.Clean(rawLog) == path.Clean(opsLog) {
		return nil, fmt.Errorf("distinct absolute Nginx event and operations logs required")
	}
	if strings.HasPrefix(path.Clean(opsLog), path.Clean(rawLog)+".") {
		return nil, fmt.Errorf("operations log must not match the raw rotation prefix")
	}
	if _, err := Verify(cfg, root); err != nil {
		return nil, err
	}
	m, err := ReadManifest(root)
	if err != nil {
		return nil, err
	}
	var publicKey string
	if indexKeyFile != "" {
		if !filepath.IsAbs(indexKeyFile) || !safeNginxPath.MatchString(indexKeyMount) {
			return nil, fmt.Errorf("IndexNow key file requires an absolute safe path")
		}
		raw, err := os.ReadFile(indexKeyFile)
		if err != nil || len(raw) > 130 || !indexKey.MatchString(strings.TrimSpace(string(raw))) {
			return nil, fmt.Errorf("invalid IndexNow public key file")
		}
		publicKey = strings.TrimSpace(string(raw))
	}
	var b bytes.Buffer
	if !host.HTTPInclude {
		b.WriteString(`worker_processes 1;
error_log /dev/null crit;
pid /tmp/hashcrab-twins-nginx.pid;
events { worker_connections 1024; }
http {
`)
		b.WriteString(`  server_tokens off;
  client_body_temp_path /tmp/hashcrab-client-body;
  proxy_temp_path /tmp/hashcrab-proxy;
  fastcgi_temp_path /tmp/hashcrab-fastcgi;
  uwsgi_temp_path /tmp/hashcrab-uwsgi;
  scgi_temp_path /tmp/hashcrab-scgi;
  gzip on;
  gzip_vary on;
  gzip_min_length 256;
  gzip_types application/json application/xml text/plain text/markdown text/css image/svg+xml;
  etag on;
  if_modified_since exact;
  charset utf-8;
  charset_types application/json application/xml text/plain text/markdown text/css image/svg+xml;
`)
	}
	b.WriteString(`
  map $remote_addr $origin {
    default external;
    127.0.0.1 internal;
    ::1 internal;
  }
  map $origin $origin_reason { external public-edge; internal loopback; }
`)
	if host.CertificateDir != "" {
		b.WriteString(`  map "$remote_addr:$http_user_agent" $twins_probe {
    ~:HashCrab-Public-Probe/1[.]0$ 2;
    default 0;
    "127.0.0.1:HashCrabMonitor/1.0" 1;
    "127.0.0.2:HashCrabMonitor/1.0" 1;
    "::1:HashCrabMonitor/1.0" 1;
  }
  map "$twins_probe:$edge_role:$twins_site:$status" $operational {
    default 0;
    ~^1: 1;
    ~^[01]:control: 1;
    ~^[01]:[^:]*:: 1;
    ~:421$ 1;
  }
  map "$twins_probe:$operational" $observation { default 0; "0:0" 1; }
  map "$twins_probe:$status" $operation { default control; ~:421$ host-mismatch; ~^1: monitor; }
`)
	} else {
		b.WriteString(`  map "$edge_role:$twins_site:$status" $operational {
    default 0;
    ~^control: 1;
    ~^[^:]*:: 1;
    ~:421$ 1;
  }
  map $operational $observation { 0 1; 1 0; }
  map $status $operation { default control; 421 host-mismatch; }
`)
	}
	if host.PublicGate != "" {
		fmt.Fprintf(&b, "  map $origin $twins_public_gate { internal /etc/nginx/nginx.conf; default %s; }\n", host.PublicGate)
	}
	b.WriteString(`  map $http_referer $ai_referrer {
    default "";
    ~^https?://(chatgpt\.com|chat\.openai\.com)(/|$) chatgpt;
    ~^https?://claude\.ai(/|$) claude;
    ~^https?://(www\.)?perplexity\.ai(/|$) perplexity;
    ~^https?://gemini\.google\.com(/|$) gemini;
    ~^https?://copilot\.microsoft\.com(/|$) copilot;
  }
  map $upstream_http_x_hashcrab_mcp_operation $mcp_operation {
    default "";
    ~^(discover|ping|tools-list|publications-list|publication-read|evidence-search|evidence-read|resources-list|resource-article|resource-fragment|resource-catalog|resource-other)$ $upstream_http_x_hashcrab_mcp_operation;
  }
  map $upstream_http_x_hashcrab_mcp_results $mcp_results {
    default 0;
    ~^([0-9]|[12][0-9]|3[0-6])$ $upstream_http_x_hashcrab_mcp_results;
  }
  log_format twins_ops escape=json '{"schema":"twins-edge-operations.v1","timestamp":"$time_iso8601","role":"$edge_role","operation":"$operation","status":$status}';
  log_format twins escape=json '{"schema":"edge_raw_event.v1","requestId":"$request_id","timestamp":"$time_iso8601","siteId":"$twins_site","hostname":"$server_name","method":"$request_method","httpVersion":"$server_protocol","path":"$log_path","routeClass":"$route_class","representation":"$representation","status":$status,"responseBytes":$body_bytes_sent,"latencyMs":0,"requestTimeSeconds":$request_time,"userAgent":"$http_user_agent","sourceIp":"$remote_addr","trafficOrigin":"$origin","originReason":"$origin_reason","originPolicyVersion":"twins-origin.v1","pageId":"$page_id","experimentId":"$twins_experiment","edgePolicyVersion":"twins-bot-policy.v1","contentSnapshotVersion":"$twins_snapshot","mcpOperation":"$mcp_operation","mcpResults":$mcp_results,"aiReferrer":"$ai_referrer"}';
`)
	if !host.HTTPInclude {
		fmt.Fprintf(&b, "  server { listen %d ssl default_server; server_name _; ssl_reject_handshake on; access_log off; }\n", port)
	}
	reader := cfg.Twins.PublicListen
	if host.ReaderSocket != "" {
		reader = "unix:" + host.ReaderSocket + ":"
	}
	for _, role := range m.Hosts {
		if host.CertificateDir != "" {
			cert = path.Join(host.CertificateDir, role.Host, "fullchain.pem")
			key = path.Join(host.CertificateDir, role.Host, "privkey.pem")
		}
		fmt.Fprintf(&b, "  server {\n    listen %d ssl; server_name %s;\n    ssl_certificate %s; ssl_certificate_key %s; ssl_protocols TLSv1.2 TLSv1.3;\n", port, role.Host, cert, key)
		fmt.Fprintf(&b, "    set $edge_role %s;\n", role.Role)
		fmt.Fprintf(&b, "    set $twins_site \"%s\"; set $twins_experiment \"%s\"; set $twins_snapshot \"%s\";\n", ngValue(role.SiteID), ngValue(m.Experiment), ngValue(m.Snapshot))
		b.WriteString("    set $log_path /unknown; set $route_class unknown; set $representation none; set $page_id \"\";\n")
		fmt.Fprintf(&b, "    if ($ssl_server_name != %s) { return 421; }\n    if ($http_host = \"\") { return 421; }\n    if ($host != %s) { return 421; }\n", role.Host, role.Host)
		fmt.Fprintf(&b, "    access_log %s twins if=$observation;\n    access_log %s twins_ops if=$operational;\n", rawLog, opsLog)
		if host.CertificateDir != "" {
			if (role.Role == "public" || role.Role == "agent") && host.PublicGate != "" {
				b.WriteString("    open_file_cache off;\n    if (!-f $twins_public_gate) { return 404; }\n")
			} else {
				b.WriteString("    if ($origin = external) { return 404; }\n")
			}
		}
		if role.Role != "control" {
			b.WriteString("    location / { return 404; }\n")
		}
		if publicKey != "" && role.Variant != "v1" {
			fmt.Fprintf(&b, "    location = /%s.txt { return 404; }\n", publicKey)
		}
		if host.Generation != "" {
			fmt.Fprintf(&b, "    location = /__hashcrab_ready { if ($origin = external) { return 404; } access_log off; default_type text/plain; return 200 '%s'; }\n", host.Generation)
		}
		for _, r := range m.Routes {
			if r.Host != role.Host {
				continue
			}
			if !safeNginxRoute.MatchString(r.Path) || !safeNginxPath.MatchString("/"+r.File) {
				return nil, fmt.Errorf("invalid static path")
			}
			fmt.Fprintf(&b, "    location = %s {\n", r.Path)
			class := routeEventClass(r.Class)
			setRoute(&b, r.Path, class, r.Format, r.Page)
			b.WriteString("      limit_except GET { deny all; }\n")
			fmt.Fprintf(&b, "      types {} default_type %s; root %s; try_files /%s =404;\n", mimeTypes[r.Format], path.Clean(documentRoot), r.File)
			b.WriteString("      add_header Cache-Control \"public, max-age=300\" always;\n      add_header X-Content-Type-Options nosniff always;\n")
			if r.Format == "html" {
				b.WriteString("      add_header Content-Language en always;\n")
			}
			if r.Canonical != "" {
				fmt.Fprintf(&b, "      add_header Link '<%s>; rel=\"canonical\"' always;\n", r.Canonical)
			}
			if r.Class == "public_openapi" {
				b.WriteString("      add_header X-Robots-Tag noindex always;\n")
			}
			b.WriteString("    }\n")
			if r.Class == "content_html" {
				redirect(&b, r.Path+"index.html", r.Path)
				if r.Path != "/" {
					redirect(&b, strings.TrimSuffix(r.Path, "/"), r.Path)
				}
			}
		}
		if role.Variant == "v1" {
			b.WriteString("    location @reader_unavailable { default_type application/json; add_header Cache-Control no-store always; add_header X-Robots-Tag noindex always; return 503 '{\"error\":\"reader unavailable\"}'; }\n")
			if publicKey != "" {
				fmt.Fprintf(&b, "    location = /%s.txt {\n", publicKey)
				setRoute(&b, "/indexnow-key", "indexnow_key", "text", "")
				if host.PublicGate != "" {
					fmt.Fprintf(&b, "      if (!-f %s) { return 404; }\n", host.PublicGate)
				}
				b.WriteString("      limit_except GET { deny all; }\n")
				fmt.Fprintf(&b, "      default_type text/plain; alias %s;\n", indexKeyMount)
				b.WriteString("      add_header Cache-Control no-store always; add_header X-Robots-Tag noindex always;\n    }\n")
			}
			if cfg.Twins.MCPEnabled {
				proxyReader(&b, "= /mcp", "/mcp", "public_mcp", reader)
			}
			proxyReader(&b, "= /api/public/v1/search", "/api/public/v1/search", "public_search", reader)
			proxyReader(&b, "^~ /api/public/v1/evidence/", "/api/public/v1/evidence/", "public_evidence", reader)
		}
		if role.Variant != "" {
			for _, old := range m.LegacyRoutes {
				for _, url := range []string{old.PreviousPath, strings.TrimSuffix(old.PreviousPath, "/"), old.PreviousPath + "index.html"} {
					if old.TargetPath != "" {
						redirect(&b, url, old.TargetPath)
					} else {
						fmt.Fprintf(&b, "    location = %s { return 410; }\n", url)
					}
				}
				if role.Variant == "v1" && old.PreviousID != "" {
					for _, format := range []string{"markdown", "json", "evidence"} {
						url, _, _ := machineRoute(old.PreviousID, format)
						fmt.Fprintf(&b, "    location = %s { default_type application/json; return 410 '{\"error\":\"withdrawn\"}'; }\n", url)
					}
				}
			}
		}
		if role.Role == "control" {
			host, port, e := net.SplitHostPort(cfg.Server.Listen)
			if e != nil || host == "" {
				return nil, fmt.Errorf("control requires explicit bind")
			}
			b.WriteString("    location / {\n")
			setRoute(&b, "/operator", "admin", "none", "")
			fmt.Fprintf(&b, "      proxy_set_header Host %s; proxy_set_header X-Forwarded-Proto https; proxy_pass http://%s;\n    }\n", role.Host, net.JoinHostPort(host, port))
		}
		b.WriteString("  }\n")
	}
	if !host.HTTPInclude {
		b.WriteString("}\n")
	}
	if host.CertificateDir != "" {
		return bytes.Replace(b.Bytes(), []byte(`"schema":"`+events.RawSchema+`"`),
			[]byte(`"schema":"`+events.ZonedTwinsSchema+`"`), 1), nil
	}
	return b.Bytes(), nil
}
func ngValue(v string) string {
	var out strings.Builder
	for _, c := range v {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._-:/", c) {
			out.WriteRune(c)
		}
	}
	return out.String()
}
func setRoute(b *bytes.Buffer, url, class, format, id string) {
	fmt.Fprintf(b, "      set $log_path %s; set $route_class %s; set $representation %s; set $page_id \"%s\";\n", url, class, format, ngValue(id))
}
func routeEventClass(c string) string {
	switch c {
	case "robots", "sitemap", "feed", "llms":
		return "discovery_" + c
	case "content_evidence":
		return "evidence_api"
	default:
		return c
	}
}
func redirect(b *bytes.Buffer, from, to string) {
	fmt.Fprintf(b, "    location = %s { return 308 %s; }\n", from, to)
}
func proxyReader(b *bytes.Buffer, location, logPath, class, backend string) {
	fmt.Fprintf(b, "    location %s {\n", location)
	setRoute(b, logPath, class, "json", "")
	fmt.Fprintf(b, "      error_page 502 503 504 = @reader_unavailable;\n      proxy_pass http://%s; proxy_http_version 1.1; proxy_set_header Host $server_name; proxy_set_header Cookie \"\"; proxy_set_header Authorization \"\"; proxy_set_header Referer \"\"; proxy_hide_header X-Hashcrab-MCP-Operation; proxy_hide_header X-Hashcrab-MCP-Results; proxy_connect_timeout 1s; proxy_read_timeout 6s; client_max_body_size 64k;\n    }\n", backend)
}
