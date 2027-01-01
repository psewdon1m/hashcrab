package classify

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/privacy"
)

const Version = "classifier.v1"

type agentRule struct {
	ProviderID  string
	Agent       config.AgentConfig
	Pattern     *regexp.Regexp
	DNSSuffixes []string
}

type networkRule struct {
	ProviderID string
	AgentID    string
	Network    *net.IPNet
}

type Classifier struct {
	DB                *sql.DB
	Protector         *privacy.Protector
	Registry          string
	agents            []agentRule
	networks          []networkRule
	Now               func() time.Time
	Resolver          DNSResolver
	reflectionFetched time.Time
	strictRole        bool
}

type DNSResolver interface {
	LookupAddr(context.Context, string) ([]string, error)
	LookupIP(context.Context, string, string) ([]net.IP, error)
}

type Decision struct {
	ClaimedAgent       string
	ProviderID         string
	AgentID            string
	AutomationClass    string
	VerificationMethod string
	IdentityConfidence string
}

func New(db *sql.DB, protector *privacy.Protector, cfg config.RegistryConfig) (*Classifier, error) {
	c := &Classifier{DB: db, Protector: protector, Registry: cfg.Version, Now: time.Now, Resolver: net.DefaultResolver, strictRole: cfg.UnambiguousRole}
	for _, provider := range cfg.Providers {
		for _, agent := range provider.Agents {
			pattern, err := regexp.Compile(agent.UserAgentPattern)
			if err != nil {
				return nil, fmt.Errorf("agent %s pattern: %w", agent.ID, err)
			}
			c.agents = append(c.agents, agentRule{ProviderID: provider.ID, Agent: agent, Pattern: pattern, DNSSuffixes: append([]string(nil), provider.DNSSuffixes...)})
		}
		for _, network := range provider.Networks {
			_, parsed, err := net.ParseCIDR(network.CIDR)
			if err != nil {
				return nil, fmt.Errorf("network %s: %w", network.CIDR, err)
			}
			c.networks = append(c.networks, networkRule{ProviderID: provider.ID, AgentID: network.AgentID, Network: parsed})
		}
	}
	if db == nil {
		return c, nil
	}
	if cfg.UnambiguousRole {
		var retrieved string
		err := db.QueryRow("SELECT retrieved_at FROM provider_registry_sources WHERE registry_version_id=? AND provider_id='reflection' AND source_url=? AND schema_version='prefixes-json.v1' AND status='ACTIVE'", cfg.Version, reflectionSource).Scan(&retrieved)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		c.reflectionFetched, _ = time.Parse(time.RFC3339Nano, retrieved)
	}
	rules, err := storedRules(db, cfg.Version)
	if err != nil {
		return nil, err
	}
	if len(rules) > 0 {
		c.agents = rules
		c.networks = nil
	}
	rows, err := db.Query(`SELECT provider_id,COALESCE(agent_id,''),cidr FROM provider_network_ranges WHERE registry_version_id=?`, cfg.Version)
	if err != nil {
		return nil, fmt.Errorf("load registry ranges: %w", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for _, rule := range c.networks {
		seen[rule.ProviderID+"\x00"+rule.AgentID+"\x00"+rule.Network.String()] = true
	}
	for rows.Next() {
		var providerID, agentID, cidr string
		if err := rows.Scan(&providerID, &agentID, &cidr); err != nil {
			return nil, err
		}
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return nil, fmt.Errorf("stored network %s: %w", cidr, err)
		}
		key := providerID + "\x00" + agentID + "\x00" + network.String()
		if !seen[key] {
			c.networks = append(c.networks, networkRule{ProviderID: providerID, AgentID: agentID, Network: network})
			seen[key] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return c, nil
}

func storedRules(db *sql.DB, version string) ([]agentRule, error) {
	rows, err := db.Query(`SELECT provider_id,agent_id,agent_name,purpose,user_agent_pattern,dns_suffixes_json
		FROM registry_agents WHERE registry_version=? ORDER BY rowid`, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rules []agentRule
	for rows.Next() {
		var r agentRule
		var suffixes string
		if err := rows.Scan(&r.ProviderID, &r.Agent.ID, &r.Agent.CanonicalName, &r.Agent.Purpose, &r.Agent.UserAgentPattern, &suffixes); err != nil {
			return nil, err
		}
		r.Pattern, err = regexp.Compile(r.Agent.UserAgentPattern)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(suffixes), &r.DNSSuffixes); err != nil {
			return nil, err
		}
		rules = append(rules, r)
	}
	return rules, rows.Err()
}

func SeedRegistry(ctx context.Context, db *sql.DB, cfg config.RegistryConfig) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = SeedRegistryTx(ctx, tx, cfg); err != nil {
		return err
	}
	return tx.Commit()
}

// SeedRegistryTx registers the configuration as part of the caller's transaction.
func SeedRegistryTx(ctx context.Context, tx *sql.Tx, cfg config.RegistryConfig) error {
	body, _ := json.Marshal(cfg)
	sum := sha256.Sum256(body)
	sourceSetHash := hex.EncodeToString(sum[:])
	now := time.Now().UTC().Format(time.RFC3339Nano)
	status := "ACTIVE"
	activatedAt := any(now)
	if _, err := tx.ExecContext(ctx, "UPDATE registry_versions SET id=id WHERE 0"); err != nil {
		return err
	}
	var activeCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM registry_versions WHERE status='ACTIVE'`).Scan(&activeCount); err != nil {
		return err
	}
	if activeCount > 0 {
		status = "INACTIVE"
		activatedAt = nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO registry_versions(id,version,source_set_hash,created_at,activated_at,status)
		VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, cfg.Version, cfg.Version, sourceSetHash, now, activatedAt, status); err != nil {
		return err
	}
	var storedHash string
	if err := tx.QueryRowContext(ctx, `SELECT source_set_hash FROM registry_versions WHERE version=?`, cfg.Version).Scan(&storedHash); err != nil {
		return err
	}
	if storedHash != sourceSetHash {
		return fmt.Errorf("immutable registry mismatch for %s", cfg.Version)
	}
	for _, provider := range cfg.Providers {
		if _, err := tx.ExecContext(ctx, `INSERT INTO providers(id,name,status) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name`, provider.ID, provider.Name, "ACTIVE"); err != nil {
			return err
		}
		providerBody, _ := json.Marshal(provider)
		providerSum := sha256.Sum256(providerBody)
		for _, agent := range provider.Agents {
			if _, err := tx.ExecContext(ctx, `INSERT INTO agents(id,provider_id,canonical_name,purpose,user_agent_pattern,status)
				VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET canonical_name=excluded.canonical_name,purpose=excluded.purpose,user_agent_pattern=excluded.user_agent_pattern`,
				agent.ID, provider.ID, agent.CanonicalName, agent.Purpose, agent.UserAgentPattern, "ACTIVE"); err != nil {
				return err
			}
			if err := captureAgent(ctx, tx, cfg.Version, provider, agent); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO provider_registry_sources(registry_version_id,provider_id,source_url,source_hash,retrieved_at,valid_from,http_status,schema_version,status)
			SELECT ?,?,?,?,?,?,?,?,? WHERE NOT EXISTS(
				SELECT 1 FROM provider_registry_sources WHERE registry_version_id=? AND provider_id=? AND source_hash=?
			)`, cfg.Version, provider.ID, "config://lab.yaml#"+provider.ID, hex.EncodeToString(providerSum[:]), now, now, 200, "registry-config.v1", "ACTIVE", cfg.Version, provider.ID, hex.EncodeToString(providerSum[:])); err != nil {
			return err
		}
		for _, network := range provider.Networks {
			ipVersion := 6
			ip, _, _ := net.ParseCIDR(network.CIDR)
			if ip.To4() != nil {
				ipVersion = 4
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO provider_network_ranges(registry_version_id,provider_id,agent_id,cidr,ip_version)
				VALUES(?,?,?,?,?) ON CONFLICT(registry_version_id,cidr,agent_id) DO NOTHING`, cfg.Version, provider.ID, nullIfEmpty(network.AgentID), network.CIDR, ipVersion); err != nil {
				return err
			}
		}
	}
	return nil
}

func captureAgent(ctx context.Context, tx *sql.Tx, version string, provider config.ProviderConfig, agent config.AgentConfig) error {
	suffixes, err := json.Marshal(provider.DNSSuffixes)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO registry_agents(registry_version,provider_id,agent_id,provider_name,agent_name,purpose,user_agent_pattern,dns_suffixes_json)
		VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(registry_version,agent_id) DO NOTHING`, version, provider.ID, agent.ID, provider.Name, agent.CanonicalName, agent.Purpose, agent.UserAgentPattern, string(suffixes))
	return err
}

func (c *Classifier) RunPending(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 250
	}
	rows, err := c.DB.QueryContext(ctx, `SELECT rf.request_id,rf.normalized_user_agent,rf.traffic_origin,rf.route_class,rf.endpoint_fingerprint,
		rf.fingerprint_version,rf.key_epoch,rp.encrypted_source_ip,rp.encryption_nonce,rp.encryption_key_epoch
		FROM request_facts rf
		LEFT JOIN request_private rp ON rp.request_id=rf.request_id
		WHERE NOT EXISTS(SELECT 1 FROM classification_events ce WHERE ce.request_id=rf.request_id AND ce.classifier_version=? AND ce.registry_version=?)
		ORDER BY rf.timestamp,rf.request_id LIMIT ?`, Version, c.Registry, limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type pending struct {
		requestID, ua, origin, route, fingerprint, fpVersion, keyEpoch string
		ciphertext, nonce, encryptionEpoch                             sql.NullString
	}
	var batch []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.requestID, &p.ua, &p.origin, &p.route, &p.fingerprint, &p.fpVersion, &p.keyEpoch, &p.ciphertext, &p.nonce, &p.encryptionEpoch); err != nil {
			return 0, err
		}
		batch = append(batch, p)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	count := 0
	for _, p := range batch {
		var ip net.IP
		if p.ciphertext.Valid && c.Protector != nil {
			ip, _ = c.Protector.Unprotect(p.requestID, privacy.ProtectedIP{Ciphertext: p.ciphertext.String, Nonce: p.nonce.String, EncryptionKeyEpoch: p.encryptionEpoch.String})
		}
		if IsProbe(p.ua, p.route) {
			p.origin = "internal"
		}
		decision, decideErr := c.DecideContext(ctx, p.ua, p.origin, ip, p.fingerprint)
		if decideErr != nil {
			return count, decideErr
		}
		now := c.Now().UTC().Format(time.RFC3339Nano)
		_, err := c.DB.ExecContext(ctx, `INSERT INTO classification_events(request_id,classifier_version,registry_version,claimed_agent,provider_id,agent_id,
			automation_class,verification_method,identity_confidence,endpoint_fingerprint,fingerprint_version,key_epoch,classified_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(request_id,classifier_version,registry_version) DO NOTHING`,
			p.requestID, Version, c.Registry, nullIfEmpty(decision.ClaimedAgent), nullIfEmpty(decision.ProviderID), nullIfEmpty(decision.AgentID),
			decision.AutomationClass, decision.VerificationMethod, decision.IdentityConfidence, p.fingerprint, p.fpVersion, p.keyEpoch, now)
		if err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// Probe labels are diagnostic, never proof of an agent identity.
func IsProbe(ua, route string) bool {
	switch strings.SplitN(ua, "/", 2)[0] {
	case "HashCrab-ReadOnly-Duty", "HashCrab-Day0-Validation", "HashCrab-Public-Probe", "HashCrab-IndexNow-Key", "HashCrabMonitor":
		return true
	}
	return false
}

const ProbeSQL = `(f.normalized_user_agent IN ('HashCrab-ReadOnly-Duty','HashCrab-Day0-Validation','HashCrab-Public-Probe','HashCrab-IndexNow-Key','HashCrabMonitor')
 OR f.normalized_user_agent GLOB 'HashCrab-ReadOnly-Duty/*' OR f.normalized_user_agent GLOB 'HashCrab-Day0-Validation/*'
 OR f.normalized_user_agent GLOB 'HashCrab-Public-Probe/*' OR f.normalized_user_agent GLOB 'HashCrab-IndexNow-Key/*'
 OR f.normalized_user_agent GLOB 'HashCrabMonitor/*' OR EXISTS(SELECT 1 FROM twins_confirmed_key_checks k WHERE k.request_id=f.request_id))`

func (c *Classifier) Decide(userAgent, origin string, ip net.IP) Decision {
	if origin != "external" {
		return Decision{AutomationClass: "internal_test", VerificationMethod: "edge_origin", IdentityConfidence: "INTERNAL"}
	}
	if c.strictRole {
		return c.unambiguous(userAgent, ip)
	}
	var claimed *agentRule
	for idx := range c.agents {
		if c.agents[idx].Pattern.MatchString(userAgent) {
			claimed = &c.agents[idx]
			break
		}
	}
	var network *networkRule
	if ip != nil {
		for idx := range c.networks {
			if c.networks[idx].Network.Contains(ip) && claimed != nil && c.networks[idx].ProviderID == claimed.ProviderID && (c.networks[idx].AgentID == "" || c.networks[idx].AgentID == claimed.Agent.ID) {
				network = &c.networks[idx]
				break
			}
		}
		if network == nil {
			for idx := range c.networks {
				if c.networks[idx].Network.Contains(ip) {
					network = &c.networks[idx]
					break
				}
			}
		}
	}
	if claimed != nil && network != nil && claimed.ProviderID == network.ProviderID && (network.AgentID == "" || network.AgentID == claimed.Agent.ID) {
		return Decision{ClaimedAgent: claimed.Agent.CanonicalName, ProviderID: claimed.ProviderID, AgentID: claimed.Agent.ID,
			AutomationClass: verifiedClass(claimed.Agent.Purpose), VerificationMethod: "official_cidr", IdentityConfidence: "VERIFIED_CIDR"}
	}
	if claimed == nil && network != nil {
		return Decision{ProviderID: network.ProviderID, AgentID: network.AgentID, AutomationClass: "verified_automation", VerificationMethod: "official_cidr", IdentityConfidence: "VERIFIED_CIDR"}
	}
	if claimed != nil {
		return Decision{ClaimedAgent: claimed.Agent.CanonicalName, ProviderID: claimed.ProviderID, AgentID: claimed.Agent.ID,
			AutomationClass: "claimed_automation", VerificationMethod: "user_agent", IdentityConfidence: "CLAIMED_ONLY"}
	}
	return Decision{AutomationClass: "unknown", VerificationMethod: "none", IdentityConfidence: "UNKNOWN"}
}

func (c *Classifier) unambiguous(userAgent string, ip net.IP) Decision {
	var claims []*agentRule
	for i := range c.agents {
		if c.agents[i].Pattern.MatchString(userAgent) {
			claims = append(claims, &c.agents[i])
		}
	}
	verified := map[string]bool{}
	var eligible bool
	for _, n := range c.networks {
		if ip == nil || !n.Network.Contains(ip) {
			continue
		}
		if n.ProviderID == "reflection" {
			age := c.Now().Sub(c.reflectionFetched)
			if c.reflectionFetched.IsZero() || age < 0 || age > 7*24*time.Hour {
				continue
			}
		}
		verified[n.ProviderID] = true
		if len(claims) == 1 && n.ProviderID == claims[0].ProviderID && (n.AgentID == "" || n.AgentID == claims[0].Agent.ID) {
			eligible = true
		}
	}
	if eligible && len(verified) == 1 {
		a := claims[0]
		return Decision{ClaimedAgent: a.Agent.CanonicalName, ProviderID: a.ProviderID, AgentID: a.Agent.ID,
			AutomationClass: verifiedClass(a.Agent.Purpose), VerificationMethod: "official_cidr", IdentityConfidence: "VERIFIED_CIDR"}
	}
	if len(verified) == 1 {
		for provider := range verified {
			return Decision{ProviderID: provider, AutomationClass: "verified_provider", VerificationMethod: "official_cidr", IdentityConfidence: "VERIFIED_PROVIDER"}
		}
	}
	if len(claims) == 1 && (len(verified) == 0 || claims[0].ProviderID == "reflection") {
		a := claims[0]
		return Decision{ClaimedAgent: a.Agent.CanonicalName, ProviderID: a.ProviderID, AgentID: a.Agent.ID,
			AutomationClass: "claimed_automation", VerificationMethod: "user_agent", IdentityConfidence: "CLAIMED_ONLY"}
	}
	return Decision{AutomationClass: "unknown", VerificationMethod: "none", IdentityConfidence: "UNKNOWN"}
}

func (c *Classifier) DecideContext(ctx context.Context, userAgent, origin string, ip net.IP, fingerprint string) (Decision, error) {
	decision := c.Decide(userAgent, origin, ip)
	if decision.IdentityConfidence != "CLAIMED_ONLY" || ip == nil || c.Resolver == nil || c.DB == nil {
		return decision, nil
	}
	var rule *agentRule
	for idx := range c.agents {
		if c.agents[idx].Agent.ID == decision.AgentID {
			rule = &c.agents[idx]
			break
		}
	}
	if rule == nil || len(rule.DNSSuffixes) == 0 {
		return decision, nil
	}
	verified, _, err := c.verifyDNS(ctx, fingerprint, decision.ProviderID, decision.AgentID, ip, rule.DNSSuffixes)
	if err != nil {
		return Decision{}, err
	}
	if verified {
		decision.VerificationMethod = "forward_confirmed_reverse_dns"
		decision.IdentityConfidence = "VERIFIED_DNS"
		decision.AutomationClass = verifiedClass(rule.Agent.Purpose)
	}
	return decision, nil
}

func (c *Classifier) verifyDNS(ctx context.Context, fingerprint, providerID, agentID string, ip net.IP, suffixes []string) (bool, string, error) {
	now := c.Now().UTC()
	var cached int
	var hostname sql.NullString
	err := c.DB.QueryRowContext(ctx, `SELECT verified,verified_hostname FROM dns_verification_cache WHERE endpoint_fingerprint=? AND provider_id=? AND agent_id=? AND expires_at>?`, fingerprint, providerID, agentID, now.Format(time.RFC3339Nano)).Scan(&cached, &hostname)
	if err == nil {
		return cached == 1, hostname.String, nil
	}
	if err != sql.ErrNoRows {
		return false, "", err
	}
	names, err := c.Resolver.LookupAddr(ctx, ip.String())
	if err != nil {
		if dnsErr, ok := err.(*net.DNSError); !ok || !dnsErr.IsNotFound {
			return false, "", err
		}
		names = nil
	}
	verifiedName := ""
	for _, name := range names {
		candidate := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
		allowed := false
		for _, suffix := range suffixes {
			normalized := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(suffix)), ".")
			if normalized != "" && strings.HasSuffix(candidate, normalized) {
				allowed = true
				break
			}
		}
		if !allowed {
			continue
		}
		addresses, lookupErr := c.Resolver.LookupIP(ctx, "ip", candidate)
		if lookupErr != nil {
			if dnsErr, ok := lookupErr.(*net.DNSError); !ok || !dnsErr.IsNotFound {
				return false, "", lookupErr
			}
			continue
		}
		for _, address := range addresses {
			if address.Equal(ip) {
				verifiedName = candidate
				break
			}
		}
		if verifiedName != "" {
			break
		}
	}
	verified := verifiedName != ""
	ttl := time.Hour
	if verified {
		ttl = 24 * time.Hour
	}
	_, err = c.DB.ExecContext(ctx, `INSERT INTO dns_verification_cache(endpoint_fingerprint,provider_id,agent_id,verified,verified_hostname,checked_at,expires_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(endpoint_fingerprint,provider_id,agent_id) DO UPDATE SET verified=excluded.verified,verified_hostname=excluded.verified_hostname,checked_at=excluded.checked_at,expires_at=excluded.expires_at`, fingerprint, providerID, agentID, boolInt(verified), nullIfEmpty(verifiedName), now.Format(time.RFC3339Nano), now.Add(ttl).Format(time.RFC3339Nano))
	return verified, verifiedName, err
}

func verifiedClass(purpose string) string {
	if strings.Contains(purpose, "search") {
		return "verified_search_bot"
	}
	return "verified_automation"
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
