package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const SingleDomainProtocol = "baseline-protocol.v2"

var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type Config struct {
	Version    string           `yaml:"version"`
	Profile    string           `yaml:"profile,omitempty"`
	Database   DatabaseConfig   `yaml:"database"`
	Paths      PathsConfig      `yaml:"paths"`
	Server     ServerConfig     `yaml:"server"`
	Security   SecurityConfig   `yaml:"security"`
	Experiment ExperimentConfig `yaml:"experiment"`
	Retention  RetentionConfig  `yaml:"retention"`
	Limits     LimitsConfig     `yaml:"limits"`
	Sites      []SiteConfig     `yaml:"sites"`
	Registry   RegistryConfig   `yaml:"registry"`
	Content    ContentConfig    `yaml:"content,omitempty"`
	Twins      TwinsConfig      `yaml:"twins,omitempty"`
}

type ContentConfig struct {
	Mode      string `yaml:"mode"`
	Directory string `yaml:"directory,omitempty"`
}

func (c ContentConfig) EffectiveMode() string {
	if c.Mode == "" {
		return "fixture"
	}
	return c.Mode
}

type DatabaseConfig struct {
	Path          string `yaml:"path"`
	BusyTimeoutMS int    `yaml:"busy_timeout_ms"`
}

type PathsConfig struct {
	RawLog      string `yaml:"raw_log"`
	Generated   string `yaml:"generated"`
	BackupDir   string `yaml:"backup_dir"`
	SafetyState string `yaml:"safety_state"`
}

type ServerConfig struct {
	Listen            string `yaml:"listen"`
	PublicBaseURL     string `yaml:"public_base_url"`
	SessionTTLMinutes int    `yaml:"session_ttl_minutes"`
}

type SecurityConfig struct {
	EncryptionKeyEnv        string `yaml:"encryption_key_env"`
	FingerprintKeyEnv       string `yaml:"fingerprint_key_env"`
	PreviousFingerprintEnv  string `yaml:"previous_fingerprint_key_env"`
	SessionKeyEnv           string `yaml:"session_key_env"`
	OwnerPasswordHashEnv    string `yaml:"owner_password_hash_env"`
	ReadOnlyPasswordHashEnv string `yaml:"readonly_password_hash_env"`
	InternalTokenEnv        string `yaml:"internal_token_env"`
	KeyEpoch                string `yaml:"key_epoch"`
	PreviousKeyEpoch        string `yaml:"previous_key_epoch"`
	FingerprintVersion      string `yaml:"fingerprint_version"`
}

type ExperimentConfig struct {
	ID                 string `yaml:"id"`
	ProtocolVersion    string `yaml:"protocol_version"`
	Seed               string `yaml:"seed"`
	PublicationBatch   string `yaml:"publication_batch"`
	SnapshotVersion    string `yaml:"snapshot_version"`
	GeneratorVersion   string `yaml:"generator_version"`
	PlannedPublishedAt string `yaml:"planned_published_at"`
	LLMSTxtEnabled     bool   `yaml:"llms_txt_enabled"`
}

type RetentionConfig struct {
	RawDays     int   `yaml:"raw_days"`
	PrivateDays int   `yaml:"private_days"`
	FactsDays   int   `yaml:"facts_days"`
	AuditDays   int   `yaml:"audit_days"`
	AuditCount  int   `yaml:"audit_count"`
	AuditBytes  int64 `yaml:"audit_bytes"`
}

type LimitsConfig struct {
	MaxEventBytes       int   `yaml:"max_event_bytes"`
	IngestionBatch      int   `yaml:"ingestion_batch"`
	ClassificationBatch int   `yaml:"classification_batch"`
	QueueCapacity       int   `yaml:"queue_capacity"`
	DiskWarningPercent  int   `yaml:"disk_warning_percent"`
	DiskLimitedPercent  int   `yaml:"disk_limited_percent"`
	DiskSafetyPercent   int   `yaml:"disk_safety_percent"`
	DiskCriticalPercent int   `yaml:"disk_critical_percent"`
	MaxBackupBytes      int64 `yaml:"max_backup_bytes"`
}

type SiteConfig struct {
	ID             string      `yaml:"id"`
	Name           string      `yaml:"name"`
	TopicType      string      `yaml:"topic_type"`
	Language       string      `yaml:"language"`
	PublicHostname string      `yaml:"public_hostname"`
	AgentHostname  string      `yaml:"agent_hostname"`
	Author         string      `yaml:"author"`
	Hubs           []HubConfig `yaml:"hubs"`
}

type HubConfig struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title"`
}

type RegistryConfig struct {
	Version         string           `yaml:"version"`
	Providers       []ProviderConfig `yaml:"providers"`
	UnambiguousRole bool             `yaml:"unambiguous_role" json:",omitempty"`
}

type ProviderConfig struct {
	ID          string                 `yaml:"id"`
	Name        string                 `yaml:"name"`
	Agents      []AgentConfig          `yaml:"agents"`
	Networks    []NetworkConfig        `yaml:"networks"`
	Sources     []RegistrySourceConfig `yaml:"sources"`
	DNSSuffixes []string               `yaml:"dns_suffixes"`
}

type AgentConfig struct {
	ID               string `yaml:"id"`
	CanonicalName    string `yaml:"canonical_name"`
	Purpose          string `yaml:"purpose"`
	UserAgentPattern string `yaml:"user_agent_pattern"`
}

type NetworkConfig struct {
	CIDR    string `yaml:"cidr"`
	AgentID string `yaml:"agent_id"`
}

type RegistrySourceConfig struct {
	URL     string `yaml:"url"`
	AgentID string `yaml:"agent_id"`
	Format  string `yaml:"format"`
}

func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if cfg.Content.Directory != "" && !filepath.IsAbs(cfg.Content.Directory) {
		path, err := filepath.Abs(filepath.Join(filepath.Dir(path), cfg.Content.Directory))
		if err != nil {
			return Config{}, err
		}
		cfg.Content.Directory = path
	}
	if cfg.Twins.Plan != "" && !filepath.IsAbs(cfg.Twins.Plan) {
		cfg.Twins.Plan, err = filepath.Abs(filepath.Join(filepath.Dir(path), cfg.Twins.Plan))
		if err != nil {
			return Config{}, err
		}
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Hostnames returns the public hosts, their agent hosts in site order, then the control host.
// The control URL determines the shared parent, including multi-label suffixes.
func (c Config) Hostnames() ([]string, error) {
	if c.IsTwins() {
		roles, err := c.HostRoles()
		if err != nil {
			return nil, err
		}
		hosts := make([]string, 0, len(roles))
		for _, role := range roles {
			hosts = append(hosts, role.Host)
		}
		return hosts, nil
	}
	control, ok := strings.CutPrefix(c.Server.PublicBaseURL, "https://")
	_, parent, _ := strings.Cut(control, ".")
	if !ok || !strings.Contains(parent, ".") {
		return nil, errors.New("server.public_base_url must be https://<host>.<base-domain>")
	}
	for label := range strings.SplitSeq(parent, ".") {
		if !hostLabel.MatchString(label) {
			return nil, errors.New("invalid base domain in server.public_base_url")
		}
	}
	hosts := make([]string, 0, 7)
	for _, site := range c.Sites {
		hosts = append(hosts, site.PublicHostname)
	}
	for _, site := range c.Sites {
		hosts = append(hosts, site.AgentHostname)
	}
	hosts = append(hosts, control)
	seen := make(map[string]bool)
	for _, host := range hosts {
		label, base, _ := strings.Cut(host, ".")
		if len(host) > 253 || !hostLabel.MatchString(label) || base != parent || seen[host] {
			return nil, fmt.Errorf("expected unique direct subdomains of %s, got %q", parent, host)
		}
		seen[host] = true
	}
	return hosts, nil
}

func (c Config) Validate() error {
	var problems []string
	if c.Profile != "" && !c.IsTwins() {
		problems = append(problems, "unknown profile")
	}
	switch c.Content.EffectiveMode() {
	case "fixture":
		if c.Content.Directory != "" {
			problems = append(problems, "fixture mode does not accept a content directory")
		}
	case "editorial":
		if c.Content.Directory == "" || (c.Experiment.LLMSTxtEnabled && !c.IsTwins()) {
			problems = append(problems, "editorial mode requires a content directory and llms.txt disabled")
		}
	default:
		problems = append(problems, "content.mode must be fixture or editorial")
	}
	required := map[string]string{
		"version": c.Version, "database.path": c.Database.Path,
		"experiment.id": c.Experiment.ID, "experiment.seed": c.Experiment.Seed,
		"experiment.snapshot_version": c.Experiment.SnapshotVersion,
		"registry.version":            c.Registry.Version,
		"security.internal_token_env": c.Security.InternalTokenEnv,
	}
	for name, value := range required {
		if strings.TrimSpace(value) == "" {
			problems = append(problems, name+" is required")
		}
	}
	if c.IsTwins() {
		if err := c.validateTwins(); err != nil {
			problems = append(problems, err.Error())
		}
	} else {
		if len(c.Sites) != 3 {
			problems = append(problems, "exactly three sites are required")
		}
		if c.Experiment.ProtocolVersion != SingleDomainProtocol {
			problems = append(problems, "expected experiment.protocol_version "+SingleDomainProtocol)
		}
	}
	if _, err := c.Hostnames(); err != nil {
		problems = append(problems, err.Error())
	}
	seenSites := map[string]bool{}
	for _, site := range c.Sites {
		if site.ID == "" || seenSites[site.ID] {
			problems = append(problems, "site IDs must be non-empty and unique")
		}
		seenSites[site.ID] = true
		if len(site.Hubs) != 4 {
			problems = append(problems, fmt.Sprintf("site %s must define four hubs", site.ID))
		}
	}
	for _, provider := range c.Registry.Providers {
		agents := map[string]bool{}
		for _, agent := range provider.Agents {
			agents[agent.ID] = true
		}
		for _, source := range provider.Sources {
			parsed, err := url.Parse(source.URL)
			if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
				problems = append(problems, fmt.Sprintf("provider %s registry source must use absolute HTTPS", provider.ID))
			}
			if source.Format != "prefixes_json" || !agents[source.AgentID] && !(c.Registry.UnambiguousRole && source.AgentID == "") {
				problems = append(problems, fmt.Sprintf("provider %s registry source format/agent is invalid", provider.ID))
			}
		}
	}
	if _, err := time.Parse(time.RFC3339, c.Experiment.PlannedPublishedAt); err != nil {
		problems = append(problems, "experiment.planned_published_at must be RFC3339 UTC")
	}
	if c.Limits.MaxEventBytes < 1024 {
		problems = append(problems, "limits.max_event_bytes must be at least 1024")
	}
	if !(c.Limits.DiskWarningPercent < c.Limits.DiskLimitedPercent &&
		c.Limits.DiskLimitedPercent < c.Limits.DiskSafetyPercent &&
		c.Limits.DiskSafetyPercent < c.Limits.DiskCriticalPercent) {
		problems = append(problems, "disk thresholds must be strictly increasing")
	}
	if c.Limits.MaxBackupBytes <= 0 || c.Limits.MaxBackupBytes > 20<<30 {
		problems = append(problems, "limits.max_backup_bytes must be between 1 and 21474836480")
	}
	if len(problems) > 0 {
		return errors.New("invalid config: " + strings.Join(problems, "; "))
	}
	return nil
}
