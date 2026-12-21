package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadProjectConfig(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "config", "lab.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Sites) != 3 {
		t.Fatalf("sites=%d, want 3", len(cfg.Sites))
	}
	if cfg.Experiment.LLMSTxtEnabled {
		t.Fatal("llms.txt must be disabled in baseline")
	}
}

func TestSingleDomainHosts(t *testing.T) {
	want := strings.Fields("web.hashcrab.example models.hashcrab.example climate.hashcrab.example agent-web.hashcrab.example agent-models.hashcrab.example agent-climate.hashcrab.example api.hashcrab.example")
	for _, path := range []string{"config/lab.yaml", "config/lab.editorial.yaml", "deploy/config/lab.production.yaml"} {
		cfg, err := Load(filepath.Join("..", "..", path))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := cfg.Hostnames(); err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s hosts=%v err=%v", path, got, err)
		}
	}
}

func TestSingleDomainRejectsMixedOrDuplicateHosts(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "config", "lab.editorial.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"web.other.example", "api.hashcrab.example", "agent-web.hashcrab.example",
		"hashcrab.example", "web.nested.hashcrab.example", "-web.hashcrab.example", "web.hashcrab.example/"} {
		cfg.Sites[0].PublicHostname = host
		if err := cfg.Validate(); err == nil {
			t.Errorf("accepted invalid host %q", host)
		}
	}
	cfg.Sites[0].PublicHostname = "web.hashcrab.example"
	cfg.Server.PublicBaseURL = "https://api.other.example"
	if err := cfg.Validate(); err == nil {
		t.Fatal("accepted control host outside the common domain")
	}
}

func TestLoadProductionConfigAndOfficialSources(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "deploy", "config", "lab.production.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	providers, sources := len(cfg.Registry.Providers), 0
	for _, provider := range cfg.Registry.Providers {
		sources += len(provider.Sources)
	}
	if providers < 7 || sources < 6 {
		t.Fatalf("providers=%d sources=%d", providers, sources)
	}
}
