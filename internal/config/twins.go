package config

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"
)

const TwinsProfile = "seo-geo-twins.v1"

type TwinsConfig struct {
	Plan              string             `yaml:"plan"`
	PublicListen      string             `yaml:"public_listen"`
	MCPEnabled        bool               `yaml:"mcp_enabled"`
	MaxBodyBytes      int64              `yaml:"max_body_bytes"`
	MaxConcurrent     int                `yaml:"max_concurrent"`
	RequestsPerSecond int                `yaml:"requests_per_second"`
	TimeoutMS         int                `yaml:"timeout_ms"`
	LegacyRoutes      []TwinsLegacyRoute `yaml:"legacy_routes,omitempty"`
}

type TwinsLegacyRoute struct {
	PreviousPath string `yaml:"previous_path" json:"previousPath"`
	PreviousID   string `yaml:"previous_id,omitempty" json:"previousId,omitempty"`
	TargetPath   string `yaml:"target_path,omitempty" json:"targetPath,omitempty"`
}

type HostRole struct {
	Role    string `json:"role"`
	SiteID  string `json:"siteId,omitempty"`
	Variant string `json:"variant,omitempty"`
	Host    string `json:"host"`
}

func (c Config) IsTwins() bool { return c.Profile == TwinsProfile }

func (c Config) HostRoles() ([]HostRole, error) {
	if !c.IsTwins() {
		hosts, err := c.Hostnames()
		if err != nil {
			return nil, err
		}
		var roles []HostRole
		for i, site := range c.Sites {
			roles = append(roles, HostRole{Role: "public", SiteID: site.ID, Host: hosts[i]})
		}
		for i, site := range c.Sites {
			roles = append(roles, HostRole{Role: "agent", SiteID: site.ID, Host: hosts[len(c.Sites)+i]})
		}
		return append(roles, HostRole{Role: "control", Host: hosts[len(hosts)-1]}), nil
	}
	control, ok := strings.CutPrefix(c.Server.PublicBaseURL, "https://api.")
	if !ok || !strings.Contains(control, ".") {
		return nil, errors.New("twins control requires https://api.<parent>")
	}
	for label := range strings.SplitSeq(control, ".") {
		if !hostLabel.MatchString(label) {
			return nil, errors.New("invalid shared parent domain")
		}
	}
	if len(c.Sites) != 4 {
		return nil, errors.New("twins require four public sites")
	}
	byID := map[string]SiteConfig{}
	for _, s := range c.Sites {
		if _, ok := byID[s.ID]; ok {
			return nil, errors.New("duplicate site ID")
		}
		byID[s.ID] = s
	}
	var roles []HostRole
	for _, rule := range []struct{ id, label, variant, agent string }{
		{"site-a", "web", "", "agent-web"}, {"site-b", "models", "", "agent-models"},
		{"site-c", "climate-a", "v1", ""}, {"site-d", "climate-b", "v0", ""},
	} {
		s, ok := byID[rule.id]
		expectedAgent := ""
		if rule.agent != "" {
			expectedAgent = rule.agent + "." + control
		}
		if !ok || s.PublicHostname != rule.label+"."+control || s.AgentHostname != expectedAgent || len(s.PublicHostname) > 253 {
			return nil, fmt.Errorf("invalid host or agent role for %s", rule.id)
		}
		roles = append(roles, HostRole{Role: "public", SiteID: s.ID, Variant: rule.variant, Host: s.PublicHostname})
		if expectedAgent != "" {
			roles = append(roles, HostRole{Role: "agent", SiteID: s.ID, Host: expectedAgent})
		}
	}
	return append(roles, HostRole{Role: "control", Host: "api." + control}), nil
}

func (c Config) validateTwins() error {
	t := c.Twins
	if c.Experiment.ProtocolVersion != TwinsProfile || c.Content.EffectiveMode() != "editorial" || !c.Experiment.LLMSTxtEnabled || t.Plan == "" {
		return errors.New("twins require the twins protocol, editorial inputs, plan and llms.txt")
	}
	ip, port, err := net.SplitHostPort(t.PublicListen)
	if err != nil || net.ParseIP(ip) == nil || !net.ParseIP(ip).IsLoopback() || port == "" {
		return errors.New("twins public reader requires a loopback listen address")
	}
	if t.MaxBodyBytes < 1024 || t.MaxBodyBytes > 65536 || t.MaxConcurrent < 1 || t.MaxConcurrent > 64 || t.RequestsPerSecond < 1 || t.RequestsPerSecond > 1000 || t.TimeoutMS < 100 || t.TimeoutMS > 5000 {
		return errors.New("invalid twins service limits")
	}
	when, err := time.Parse(time.RFC3339, c.Experiment.PlannedPublishedAt)
	if err != nil || when.Location() != time.UTC {
		return errors.New("twins publication requires explicit UTC")
	}
	var a, b SiteConfig
	for _, s := range c.Sites {
		if s.ID == "site-c" {
			a = s
		}
		if s.ID == "site-d" {
			b = s
		}
	}
	if a.Name != b.Name || a.Author != b.Author || a.Language != b.Language || a.TopicType != b.TopicType || !slices.Equal(a.Hubs, b.Hubs) {
		return errors.New("climate variants must have identical editorial settings")
	}
	return nil
}

// TwinsSource configures the existing editorial renderer for unique records.
func (c Config) TwinsSource() Config {
	parent := strings.TrimPrefix(c.Server.PublicBaseURL, "https://api.")
	c.Profile = ""
	c.Twins = TwinsConfig{}
	c.Experiment.LLMSTxtEnabled = false
	c.Experiment.ProtocolVersion = SingleDomainProtocol
	c.Experiment.Seed = "hashcrab-baseline-seed-v1"
	var sites []SiteConfig
	for _, id := range []string{"site-a", "site-b", "site-c"} {
		for _, s := range c.Sites {
			if s.ID != id {
				continue
			}
			if id == "site-c" {
				s.AgentHostname = "agent-climate." + parent
			}
			sites = append(sites, s)
		}
	}
	c.Sites = sites
	return c
}
