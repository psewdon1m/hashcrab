package classify

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
)

type RegistryUpdateResult struct {
	Version       string            `json:"version"`
	SourceSetHash string            `json:"sourceSetHash"`
	Sources       map[string]string `json:"sourceHashes"`
	Ranges        int               `json:"ranges"`
	Activated     bool              `json:"activated"`
}

type prefixDocument struct {
	CreationTime string `json:"creationTime"`
	Prefixes     []struct {
		IPv4 string `json:"ipv4Prefix"`
		IPv6 string `json:"ipv6Prefix"`
	} `json:"prefixes"`
}

type fetchedSource struct {
	providerID, agentID, sourceURL, hash, validFrom string
	ranges                                          []string
}

func UpdateRegistry(ctx context.Context, db *sql.DB, cfg config.RegistryConfig, client *http.Client, activate bool) (RegistryUpdateResult, error) {
	update, err := FetchRegistry(ctx, cfg, client)
	if err != nil {
		return RegistryUpdateResult{}, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return RegistryUpdateResult{}, err
	}
	defer tx.Rollback()
	result, err := update.Apply(ctx, tx, activate)
	if err != nil {
		return RegistryUpdateResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return RegistryUpdateResult{}, err
	}
	return result, nil
}

// RegistryUpdate holds validated remote inputs awaiting a database transaction.
type RegistryUpdate struct {
	cfg     config.RegistryConfig
	fetched []fetchedSource
}

// FetchRegistry reads and validates the feeds without taking a SQLite writer lock.
const reflectionSource = "https://reflection.ai/bot/ips.json"

// Extend only fetched twins registries. Existing windows retain their immutable seed and range set.
func WithReflection(cfg config.RegistryConfig) config.RegistryConfig {
	if cfg.Version != "twins-registry.v1" || !cfg.UnambiguousRole {
		return cfg
	}
	cfg.Providers = append(append([]config.ProviderConfig(nil), cfg.Providers...), config.ProviderConfig{
		ID: "reflection", Name: "Reflection AI",
		Sources: []config.RegistrySourceConfig{{URL: reflectionSource, AgentID: "reflection:reflectionbot", Format: "prefixes_json"}},
		Agents:  []config.AgentConfig{{ID: "reflection:reflectionbot", CanonicalName: "Reflectionbot", Purpose: "ai_training", UserAgentPattern: `(?i)\bReflectionbot\b`}},
	})
	return cfg
}

func FetchRegistry(ctx context.Context, cfg config.RegistryConfig, client *http.Client) (*RegistryUpdate, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) > 3 || len(via) > 0 && req.URL.Host != via[0].URL.Host {
				return fmt.Errorf("registry redirect rejected")
			}
			return nil
		}}
	}
	var fetched []fetchedSource
	for _, provider := range cfg.Providers {
		for _, source := range provider.Sources {
			if source.Format != "prefixes_json" {
				return nil, fmt.Errorf("unsupported registry source format %q", source.Format)
			}
			parsed, err := url.Parse(source.URL)
			if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
				return nil, fmt.Errorf("registry source must be an absolute HTTPS URL: %s", source.URL)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Accept", "application/json")
			req.Header.Set("User-Agent", "HashcrabRegistry/"+Version)
			response, err := client.Do(req)
			if err != nil {
				return nil, fmt.Errorf("fetch %s: %w", source.URL, err)
			}
			body, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20+1))
			response.Body.Close()
			if readErr != nil {
				return nil, readErr
			}
			if response.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("fetch %s: HTTP %d", source.URL, response.StatusCode)
			}
			if len(body) > 4<<20 {
				return nil, fmt.Errorf("registry source exceeds 4 MiB")
			}
			var document prefixDocument
			if err := json.Unmarshal(body, &document); err != nil {
				return nil, fmt.Errorf("decode %s: %w", source.URL, err)
			}
			item := fetchedSource{providerID: provider.ID, agentID: source.AgentID, sourceURL: source.URL, validFrom: document.CreationTime}
			sum := sha256.Sum256(body)
			item.hash = hex.EncodeToString(sum[:])
			seen := map[string]bool{}
			for _, prefix := range document.Prefixes {
				cidr := prefix.IPv4
				if cidr == "" {
					cidr = prefix.IPv6
				}
				if cidr == "" {
					return nil, fmt.Errorf("empty prefix in %s", source.URL)
				}
				if _, _, err := net.ParseCIDR(cidr); err != nil {
					return nil, fmt.Errorf("invalid prefix %s in %s", cidr, source.URL)
				}
				if !seen[cidr] {
					seen[cidr] = true
					item.ranges = append(item.ranges, cidr)
				}
			}
			if len(item.ranges) == 0 {
				return nil, fmt.Errorf("registry source %s returned no ranges", source.URL)
			}
			sort.Strings(item.ranges)
			fetched = append(fetched, item)
		}
	}
	if len(fetched) == 0 {
		return nil, fmt.Errorf("no remote registry sources configured")
	}
	return &RegistryUpdate{cfg: cfg, fetched: fetched}, nil
}

// SeedAndActivate applies the configured seed and fetched registry together.
func (update *RegistryUpdate) SeedAndActivate(ctx context.Context, tx *sql.Tx, cfg config.RegistryConfig) error {
	if err := SeedRegistryTx(ctx, tx, cfg); err != nil {
		return err
	}
	_, err := update.Apply(ctx, tx, true)
	return err
}

// Apply stores the fetched snapshot as part of the caller's transaction.
func (update *RegistryUpdate) Apply(ctx context.Context, tx *sql.Tx, activate bool) (RegistryUpdateResult, error) {
	cfg, fetched := update.cfg, update.fetched
	h := sha256.New()
	registryBody, err := json.Marshal(cfg)
	if err != nil {
		return RegistryUpdateResult{}, err
	}
	h.Write(registryBody)
	sources := map[string]string{}
	rangeCount := 0
	for _, item := range fetched {
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\n", item.providerID, item.agentID, item.sourceURL, item.hash)
		sources[item.sourceURL] = item.hash
		rangeCount += len(item.ranges)
	}
	setHash := hex.EncodeToString(h.Sum(nil))
	version := cfg.Version + "-" + setHash[:12]
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, "UPDATE registry_versions SET id=id WHERE 0"); err != nil {
		return RegistryUpdateResult{}, err
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM registry_versions WHERE id=?`, version).Scan(&exists); err != nil {
		return RegistryUpdateResult{}, err
	}
	if exists > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE provider_registry_sources SET retrieved_at=? WHERE registry_version_id=? AND schema_version='prefixes-json.v1'`, now, version); err != nil {
			return RegistryUpdateResult{}, err
		}
		if activate {
			if _, err := tx.ExecContext(ctx, `UPDATE registry_versions SET status=CASE WHEN id=? THEN 'ACTIVE' WHEN status='ACTIVE' THEN 'INACTIVE' ELSE status END,activated_at=CASE WHEN id=? THEN COALESCE(activated_at,?) ELSE activated_at END`, version, version, now); err != nil {
				return RegistryUpdateResult{}, err
			}
		}
		return RegistryUpdateResult{Version: version, SourceSetHash: setHash, Sources: sources, Ranges: rangeCount, Activated: activate}, nil
	}
	status := "CANDIDATE"
	var activated any = nil
	if activate {
		status = "ACTIVE"
		activated = now
		if _, err := tx.ExecContext(ctx, `UPDATE registry_versions SET status='INACTIVE' WHERE status='ACTIVE'`); err != nil {
			return RegistryUpdateResult{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO registry_versions(id,version,source_set_hash,created_at,activated_at,status) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET activated_at=COALESCE(excluded.activated_at,registry_versions.activated_at),status=excluded.status`, version, version, setHash, now, activated, status); err != nil {
		return RegistryUpdateResult{}, err
	}
	for _, provider := range cfg.Providers {
		if _, err := tx.ExecContext(ctx, `INSERT INTO providers(id,name,status) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name`, provider.ID, provider.Name, "ACTIVE"); err != nil {
			return RegistryUpdateResult{}, err
		}
		for _, agent := range provider.Agents {
			if _, err := tx.ExecContext(ctx, `INSERT INTO agents(id,provider_id,canonical_name,purpose,user_agent_pattern,status) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET canonical_name=excluded.canonical_name,purpose=excluded.purpose,user_agent_pattern=excluded.user_agent_pattern`, agent.ID, provider.ID, agent.CanonicalName, agent.Purpose, agent.UserAgentPattern, "ACTIVE"); err != nil {
				return RegistryUpdateResult{}, err
			}
			if err := captureAgent(ctx, tx, version, provider, agent); err != nil {
				return RegistryUpdateResult{}, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM provider_network_ranges WHERE registry_version_id=?`, version); err != nil {
		return RegistryUpdateResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM provider_registry_sources WHERE registry_version_id=?`, version); err != nil {
		return RegistryUpdateResult{}, err
	}
	for _, provider := range cfg.Providers {
		for _, network := range provider.Networks {
			ip, _, err := net.ParseCIDR(network.CIDR)
			if err != nil {
				return RegistryUpdateResult{}, err
			}
			family := 6
			if ip.To4() != nil {
				family = 4
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO provider_network_ranges(registry_version_id,provider_id,agent_id,cidr,ip_version)
				VALUES(?,?,?,?,?) ON CONFLICT(registry_version_id,cidr,agent_id) DO NOTHING`, version, provider.ID, nullIfEmpty(network.AgentID), network.CIDR, family); err != nil {
				return RegistryUpdateResult{}, err
			}
		}
	}
	for _, item := range fetched {
		validFrom := item.validFrom
		if strings.TrimSpace(validFrom) == "" {
			validFrom = now
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO provider_registry_sources(registry_version_id,provider_id,agent_id,source_url,source_hash,retrieved_at,valid_from,http_status,schema_version,status) VALUES(?,?,?,?,?,?,?,?,?,?)`, version, item.providerID, nullIfEmpty(item.agentID), item.sourceURL, item.hash, now, validFrom, 200, "prefixes-json.v1", "ACTIVE"); err != nil {
			return RegistryUpdateResult{}, err
		}
		for _, cidr := range item.ranges {
			ip, _, _ := net.ParseCIDR(cidr)
			ipVersion := 6
			if ip.To4() != nil {
				ipVersion = 4
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO provider_network_ranges(registry_version_id,provider_id,agent_id,cidr,ip_version) VALUES(?,?,?,?,?)`, version, item.providerID, nullIfEmpty(item.agentID), cidr, ipVersion); err != nil {
				return RegistryUpdateResult{}, err
			}
		}
	}
	return RegistryUpdateResult{Version: version, SourceSetHash: setHash, Sources: sources, Ranges: rangeCount, Activated: activate}, nil
}

func ActiveRegistryVersion(ctx context.Context, db *sql.DB, fallback string) (string, error) {
	var version string
	err := db.QueryRowContext(ctx, `SELECT version FROM registry_versions WHERE status='ACTIVE' ORDER BY activated_at DESC,created_at DESC LIMIT 1`).Scan(&version)
	if err == sql.ErrNoRows {
		return fallback, nil
	}
	return version, err
}
