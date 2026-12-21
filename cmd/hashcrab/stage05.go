package main

import (
	"errors"
	"flag"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"gopkg.in/yaml.v3"
)

var publicationZone = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)
var publicationLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)

func configureDeployment(out io.Writer, fs *flag.FlagSet, configPath *string, args []string) error {
	zone := fs.String("zone", "", "reviewed DNS zone")
	published := fs.String("published", "", "reviewed publication time in UTC")
	snapshot := fs.String("snapshot", "", "immutable editorial snapshot version")
	epoch := fs.String("epoch", "", "current key epoch")
	previous := fs.String("previous-epoch", "", "optional previous key epoch")
	controlPort := fs.String("control-port", "18080", "loopback port published by Compose")
	mcp := fs.Bool("mcp", true, "enable public MCP after a separate admission")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	_, dateErr := time.Parse(time.RFC3339, *published)
	if !cfg.IsTwins() || !publicationZone.MatchString(*zone) || dateErr != nil || !strings.HasSuffix(*published, "Z") ||
		!publicationLabel.MatchString(*snapshot) || !publicationLabel.MatchString(*epoch) || *previous != "" && !publicationLabel.MatchString(*previous) {
		return errors.New("invalid twins zone, publication, snapshot, or key epoch")
	}
	const templateZone = "hashcrab.example"
	for i := range cfg.Sites {
		cfg.Sites[i].PublicHostname = strings.TrimSuffix(cfg.Sites[i].PublicHostname, templateZone) + *zone
		if cfg.Sites[i].AgentHostname != "" {
			cfg.Sites[i].AgentHostname = strings.TrimSuffix(cfg.Sites[i].AgentHostname, templateZone) + *zone
		}
	}
	cfg.Server.PublicBaseURL = "https://api." + *zone
	cfg.Server.Listen = "127.0.0.1:" + *controlPort
	cfg.Twins.MCPEnabled = *mcp
	cfg.Twins.Plan = "/inputs/twin-plan.json"
	cfg.Content.Directory = "/inputs/editorial"
	cfg.Database.Path = "/private/observation.db"
	cfg.Paths.Generated = "/published"
	cfg.Paths.RawLog = "/edge/edge.ndjson"
	cfg.Paths.BackupDir = "/private/backups"
	cfg.Paths.SafetyState = "/private/safety.json"
	cfg.Experiment.PlannedPublishedAt = *published
	cfg.Experiment.SnapshotVersion = *snapshot
	cfg.Security.KeyEpoch = *epoch
	cfg.Security.PreviousKeyEpoch = *previous
	if err := cfg.Validate(); err != nil {
		return err
	}
	return yaml.NewEncoder(out).Encode(cfg)
}
