package ops

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

type MonitorEndpoint struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Contains string `json:"contains,omitempty"`
}

type MonitorResult struct {
	Checked  int      `json:"checked"`
	Healthy  int      `json:"healthy"`
	Failed   int      `json:"failed"`
	Failures []string `json:"failures,omitempty"`
}

func MonitorSites(ctx context.Context, db *sql.DB, cfg config.Config, client *http.Client, internalToken string) (MonitorResult, error) {
	if cfg.IsTwins() {
		return MonitorTwins(ctx, db, cfg, client, time.Now().UTC())
	}
	result, err := MonitorLocal(ctx, db, cfg, time.Now())
	if err != nil {
		return result, err
	}
	var endpoints []MonitorEndpoint
	for _, site := range cfg.Sites {
		endpoints = append(endpoints,
			MonitorEndpoint{site.ID + ":home", "https://" + site.PublicHostname + "/", `rel="canonical"`},
			MonitorEndpoint{site.ID + ":robots", "https://" + site.PublicHostname + "/robots.txt", "Sitemap:"},
			MonitorEndpoint{site.ID + ":sitemap", "https://" + site.PublicHostname + "/sitemap-index.xml", "sitemapindex"},
			MonitorEndpoint{site.ID + ":agent-manifest", "https://" + site.AgentHostname + "/.well-known/c4c.json", `"mode": "OFF"`},
		)
	}
	remote, err := MonitorEndpoints(ctx, db, client, internalToken, endpoints)
	result.Checked += remote.Checked
	result.Healthy += remote.Healthy
	result.Failed += remote.Failed
	result.Failures = append(result.Failures, remote.Failures...)
	return result, err
}

func MonitorLocal(ctx context.Context, db *sql.DB, cfg config.Config, now time.Time) (MonitorResult, error) {
	now = now.UTC()
	type check struct {
		name, severity, code, message string
		healthy                       bool
		details                       map[string]any
	}
	checks := make([]check, 0, 4)

	var mismatches int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingestion_reconciliations WHERE status!='OK'`).Scan(&mismatches); err != nil {
		return MonitorResult{}, err
	}
	checks = append(checks, check{"reconciliation", "CRITICAL", "RECONCILIATION_FAILED", "ingestion reconciliation contains mismatches", mismatches == 0, map[string]any{"mismatches": mismatches}})

	var deadLetters int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingestion_dead_letters WHERE resolved_at IS NULL`).Scan(&deadLetters); err != nil {
		return MonitorResult{}, err
	}
	checks = append(checks, check{"dead-letters", "WARNING", "DEAD_LETTER_BACKLOG", "unresolved ingestion dead letters require review", deadLetters == 0, map[string]any{"unresolved": deadLetters}})

	rawInfo, rawErr := os.Stat(cfg.Paths.RawLog)
	var committed sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT last_committed_offset FROM ingestion_files WHERE path=? ORDER BY id DESC LIMIT 1`, cfg.Paths.RawLog).Scan(&committed); err != nil && err != sql.ErrNoRows {
		return MonitorResult{}, err
	}
	pendingBytes := int64(0)
	staleFor := time.Duration(0)
	rawHealthy := rawErr == nil
	if rawErr == nil {
		pendingBytes = rawInfo.Size() - committed.Int64
		if pendingBytes < 0 {
			pendingBytes = rawInfo.Size()
		}
		if pendingBytes > 0 {
			staleFor = now.Sub(rawInfo.ModTime().UTC())
			rawHealthy = staleFor <= 2*time.Minute
		}
	} else if !os.IsNotExist(rawErr) {
		return MonitorResult{}, rawErr
	}
	checks = append(checks, check{"ingestion-lag", "CRITICAL", "INGESTION_LAG", "active edge log is missing or has stale uncommitted bytes", rawHealthy, map[string]any{"path": cfg.Paths.RawLog, "pendingBytes": pendingBytes, "staleSeconds": int64(staleFor.Seconds())}})

	entries, err := os.ReadDir(cfg.Paths.BackupDir)
	maxAge := 36 * time.Hour
	if cfg.IsTwins() {
		maxAge = 24*time.Hour + 15*time.Minute
	}
	backupHealthy := err == nil
	latestBackup := time.Time{}
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() || strings.ToLower(filepath.Ext(entry.Name())) != ".zip" {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil {
				return MonitorResult{}, infoErr
			}
			if info.Size() > 0 && info.ModTime().After(latestBackup) {
				latestBackup = info.ModTime().UTC()
			}
		}
		backupHealthy = !latestBackup.IsZero() && now.Sub(latestBackup) <= maxAge
	} else if !os.IsNotExist(err) {
		return MonitorResult{}, err
	}
	backupAge := int64(-1)
	if !latestBackup.IsZero() {
		backupAge = int64(now.Sub(latestBackup).Seconds())
	}
	checks = append(checks, check{"backup-freshness", "WARNING", "BACKUP_STALE", "no recent non-empty backup ZIP exists", backupHealthy, map[string]any{"directory": cfg.Paths.BackupDir, "ageSeconds": backupAge, "maximumAgeSeconds": int64(maxAge.Seconds())}})

	result := MonitorResult{Checked: len(checks)}
	for _, item := range checks {
		if err := setHealthAlert(ctx, db, item.code, item.severity, item.message, item.details, item.healthy, now); err != nil {
			return result, err
		}
		if item.healthy {
			result.Healthy++
		} else {
			result.Failed++
			result.Failures = append(result.Failures, item.name)
		}
	}
	return result, nil
}

func setHealthAlert(ctx context.Context, db *sql.DB, code, severity, message string, details map[string]any, healthy bool, now time.Time) error {
	id := "health-" + strings.ToLower(strings.ReplaceAll(code, "_", "-"))
	if healthy {
		_, err := db.ExecContext(ctx, `UPDATE alerts SET closed_at=? WHERE id=? AND closed_at IS NULL`, now.Format(time.RFC3339Nano), id)
		return err
	}
	body, _ := json.Marshal(details)
	_, err := db.ExecContext(ctx, `INSERT INTO alerts(id,severity,code,opened_at,message,details_json) VALUES(?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET severity=excluded.severity,code=excluded.code,
		opened_at=CASE WHEN alerts.closed_at IS NULL THEN alerts.opened_at ELSE excluded.opened_at END,
		closed_at=NULL,message=excluded.message,details_json=excluded.details_json`,
		id, severity, code, now.Format(time.RFC3339Nano), message, string(body))
	return err
}

func MonitorEndpoints(ctx context.Context, db *sql.DB, client *http.Client, internalToken string, endpoints []MonitorEndpoint) (MonitorResult, error) {
	if strings.TrimSpace(internalToken) == "" {
		return MonitorResult{}, fmt.Errorf("internal monitor token is required")
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	result := MonitorResult{Checked: len(endpoints)}
	for _, endpoint := range endpoints {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.URL, nil)
		if err != nil {
			return result, err
		}
		req.Header.Set("X-Hashcrab-Internal-Token", internalToken)
		req.Header.Set("User-Agent", "HashcrabMonitor/1.0")
		response, requestErr := client.Do(req)
		body := []byte(nil)
		if requestErr == nil {
			body, err = io.ReadAll(io.LimitReader(response.Body, 1<<20))
			response.Body.Close()
			if err != nil {
				requestErr = err
			}
		}
		healthy := requestErr == nil && response.StatusCode >= 200 && response.StatusCode < 400 && (endpoint.Contains == "" || strings.Contains(string(body), endpoint.Contains))
		alertID := monitorAlertID(endpoint.URL)
		state, statusCode := "Unavailable", 0
		if response != nil {
			statusCode = response.StatusCode
		}
		if healthy {
			state = "Healthy"
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO observation_host_health(endpoint,checked_at,state,status_code) VALUES(?,?,?,?)
			ON CONFLICT(endpoint) DO UPDATE SET checked_at=excluded.checked_at,state=excluded.state,status_code=excluded.status_code`,
			endpoint.URL, time.Now().UTC().Format(time.RFC3339Nano), state, statusCode); err != nil {
			return result, err
		}
		if healthy {
			result.Healthy++
			if _, err := db.ExecContext(ctx, `UPDATE alerts SET closed_at=? WHERE id=? AND closed_at IS NULL`, time.Now().UTC().Format(time.RFC3339Nano), alertID); err != nil {
				return result, err
			}
			continue
		}
		result.Failed++
		result.Failures = append(result.Failures, endpoint.Name)
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		details, _ := json.Marshal(map[string]any{"endpoint": endpoint.URL, "expectedContains": endpoint.Contains, "httpStatus": status})
		message := "endpoint health contract failed"
		if requestErr != nil {
			message = "endpoint request failed"
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO alerts(id,severity,code,opened_at,message,details_json) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET severity=excluded.severity,code=excluded.code,closed_at=NULL,message=excluded.message,details_json=excluded.details_json`, alertID, "CRITICAL", "SITE_OR_TLS_UNAVAILABLE", time.Now().UTC().Format(time.RFC3339Nano), message, string(details)); err != nil {
			return result, err
		}
	}
	return result, nil
}

func monitorAlertID(endpoint string) string {
	sum := sha256.Sum256([]byte(endpoint))
	return "monitor-" + hex.EncodeToString(sum[:8])
}
