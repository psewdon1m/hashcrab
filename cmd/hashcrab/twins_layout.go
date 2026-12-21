package main

import (
	"errors"
	"io"
	"path/filepath"

	"github.com/hashcrab/hashcrab/internal/config"
	"gopkg.in/yaml.v3"
)

func writeTwinsLayout(out io.Writer, cfg config.Config, prefix string) error {
	if !cfg.IsTwins() || !filepath.IsAbs(prefix) || filepath.Clean(prefix) == string(filepath.Separator) {
		return errors.New("twins installation requires an absolute dedicated prefix")
	}
	cfg.Content.Directory = filepath.Join(prefix, "inputs", "editorial")
	cfg.Twins.Plan = filepath.Join(prefix, "inputs", "twin-plan.json")
	cfg.Database.Path = filepath.Join(prefix, "private", "observation.db")
	cfg.Paths.Generated = filepath.Join(prefix, "current")
	cfg.Paths.RawLog = filepath.Join(prefix, "logs", "edge.ndjson")
	cfg.Paths.BackupDir = filepath.Join(prefix, "private", "backups")
	cfg.Paths.SafetyState = filepath.Join(prefix, "private", "safety.json")
	return yaml.NewEncoder(out).Encode(cfg)
}
