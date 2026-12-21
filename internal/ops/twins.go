package ops

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/twins"
)

type twinProbe struct {
	side, code, host, path, digest string
	status                         int
}

func MonitorTwins(ctx context.Context, db *sql.DB, cfg config.Config, client *http.Client, now time.Time) (MonitorResult, error) {
	result, err := MonitorLocal(ctx, db, cfg, now)
	if err != nil {
		return result, err
	}
	if err = monitorIndexQueue(ctx, db, now); err != nil {
		return result, err
	}
	result.Checked++
	if _, err = twins.Verify(cfg, cfg.Paths.Generated); err != nil {
		result.Failed++
		result.Failures = append(result.Failures, "twins:release-integrity")
		return result, setHealthAlert(ctx, db, "TWINS_RELEASE", "CRITICAL", "Twin release integrity failed", map[string]any{"action": "stop activation and restore the last verified release"}, false, now)
	}
	result.Healthy++
	if err = setHealthAlert(ctx, db, "TWINS_RELEASE", "CRITICAL", "Twin release integrity failed", nil, true, now); err != nil {
		return result, err
	}
	m, err := twins.ReadManifest(cfg.Paths.Generated)
	if err != nil {
		return result, err
	}
	if client == nil {
		dialer := net.Dialer{Timeout: 3 * time.Second}
		client = &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				_, port, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
			}}}
	}
	probes := []twinProbe{}
	for _, r := range m.Routes {
		if r.Class == "content_html" && r.Path == "/" || r.Path == "/llms.txt" || r.Path == "/sitemap.xml" || r.Class == "c4c_manifest" {
			probes = append(probes, twinProbe{r.Site, "static", r.Host, r.Path, m.Files[r.File], 200})
		}
	}
	for _, role := range m.Hosts {
		if role.Role == "control" {
			probes = append(probes, twinProbe{"control", "operator", role.Host, "/healthz", "", 200})
		}
		switch role.Variant {
		case "v1":
			if cfg.Twins.MCPEnabled {
				probes = append(probes, twinProbe{"v1", "mcp-schema", role.Host, "/mcp", "", 200})
			} else {
				probes = append(probes, twinProbe{"v1", "boundary", role.Host, "/mcp", "", 404})
			}
		case "v0":
			for _, path := range []string{"/mcp", "/llms.txt", "/sitemap.xml", "/api/public/v1/search", "/api/public/v1/openapi.json"} {
				probes = append(probes, twinProbe{"v0", "boundary", role.Host, path, "", 404})
			}
		}
	}
	for _, p := range probes {
		req, err := p.request(ctx)
		if err != nil {
			return result, err
		}
		req.Header.Set("User-Agent", "HashCrabMonitor/1.0")
		response, reqErr := client.Do(req)
		status, healthy, immediate := 0, false, false
		if reqErr == nil {
			status = response.StatusCode
			raw, readErr := io.ReadAll(io.LimitReader(response.Body, 8<<20))
			response.Body.Close()
			healthy = readErr == nil && status == p.status && (p.digest == "" || twins.Digest(raw) == p.digest)
			if healthy && p.code == "mcp-schema" {
				healthy = validMCPHealthSchema(raw)
			}
			immediate = !healthy && (p.code == "boundary" || (p.digest != "" || p.code == "mcp-schema") && status == p.status)
		}
		result.Checked++
		if healthy {
			result.Healthy++
		} else {
			result.Failed++
			result.Failures = append(result.Failures, p.side+":"+p.code+":"+p.path)
		}
		if err = saveTwinsProbe(ctx, db, p, now, status, healthy, immediate); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (p twinProbe) request(ctx context.Context) (*http.Request, error) {
	target := "https://" + p.host + p.path
	if p.code != "mcp-schema" {
		return http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	}
	const method = "tools/list"
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":{"_meta":{"io.modelcontextprotocol/protocolVersion":%q}}}`, method, twins.MCPVersion)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", twins.MCPVersion)
	req.Header.Set("Mcp-Method", method)
	return req, nil
}

func validMCPHealthSchema(raw []byte) bool {
	var response struct {
		JSONRPC string
		ID      int
		Result  struct {
			Tools []struct {
				Name                      string
				InputSchema, OutputSchema struct {
					Type string
				}
			}
		}
	}
	if json.Unmarshal(raw, &response) != nil || response.JSONRPC != "2.0" || response.ID != 1 || len(response.Result.Tools) != 4 {
		return false
	}
	remaining := map[string]bool{"list_publications": true, "get_publication": true, "search_evidence": true, "get_evidence": true}
	for _, tool := range response.Result.Tools {
		if !remaining[tool.Name] || tool.InputSchema.Type != "object" || tool.OutputSchema.Type != "object" {
			return false
		}
		delete(remaining, tool.Name)
	}
	return true
}

func monitorIndexQueue(ctx context.Context, db *sql.DB, now time.Time) error {
	stamp := func(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000") }
	var count int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM twins_index_queue
 WHERE mode='live' AND (state IN ('exhausted','uncertain','rejected')
 OR (state IN ('pending','retry') AND next_attempt<?)
 OR (state='sending' AND attempted_at<?)
 OR (state='awaiting_key' AND attempted_at<?))`, stamp(now.Add(-time.Hour)), stamp(now.Add(-time.Minute)), stamp(now.Add(-24*time.Hour))).Scan(&count)
	if err != nil {
		return err
	}
	return setHealthAlert(ctx, db, "TWINS_INDEXNOW_QUEUE", "WARNING", "IndexNow queue requires review", map[string]any{"events": count, "action": "check provider state without resending uncertain deliveries"}, count == 0, now)
}

func saveTwinsProbe(ctx context.Context, db *sql.DB, p twinProbe, now time.Time, status int, healthy, immediate bool) error {
	id := fmt.Sprintf("TWINS_%s_%s", strings.ToUpper(p.code), twins.Digest([]byte(p.host + p.path))[:16])
	if healthy {
		if _, err := db.ExecContext(ctx, "DELETE FROM twins_probe_states WHERE probe=?", id); err != nil {
			return err
		}
		return setHealthAlert(ctx, db, id, "CRITICAL", "Twins route restored", nil, true, now)
	}
	var stamp string
	var streak int
	err := db.QueryRowContext(ctx, "SELECT last_failure_at,consecutive_failures FROM twins_probe_states WHERE probe=?", id).Scan(&stamp, &streak)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if stamp != "" {
		previous, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return err
		}
		if !immediate && now.Sub(previous) < time.Minute {
			return nil
		}
	}
	streak++
	if _, err = db.ExecContext(ctx, `INSERT INTO twins_probe_states(probe,last_failure_at,consecutive_failures) VALUES(?,?,?)
 ON CONFLICT(probe) DO UPDATE SET last_failure_at=excluded.last_failure_at,consecutive_failures=excluded.consecutive_failures`, id, now.Format(time.RFC3339Nano), streak); err != nil {
		return err
	}
	if !immediate && streak < 2 {
		return nil
	}
	return setHealthAlert(ctx, db, id, "CRITICAL", "Twins route health check failed", map[string]any{"side": p.side, "route": p.path, "status": status, "attempts": streak, "action": "verify release and restore the affected service"}, false, now)
}
