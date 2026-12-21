package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
)

type caseResult struct {
	Status   string         `json:"status"`
	Expected map[string]any `json:"expected"`
	Actual   map[string]any `json:"actual"`
	Error    string         `json:"error,omitempty"`
}

type evidence struct {
	TestData     bool                  `json:"testData"`
	ManifestHash string                `json:"manifestHash"`
	Cases        map[string]caseResult `json:"cases"`
	Error        string                `json:"error,omitempty"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "config/lab.yaml", "experiment config")
	root := flag.String("root", "", "existing release to verify without editing")
	out := flag.String("out", "", "new evidence directory")
	serve := flag.Bool("serve", false, "open a loopback HTTPS demo after verification")
	load := flag.Bool("load", false, "run the 100,000-request concurrent intake check")
	flag.Parse()
	if *out == "" {
		return errors.New("--out must point to a new evidence directory")
	}
	if *root != "" {
		if err := separateEvidence(*root, *out); err != nil {
			return err
		}
	}
	if err := os.Mkdir(*out, 0o700); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "hashcrab-stage01-data-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	ctx := context.Background()
	ev := evidence{TestData: true, Cases: map[string]caseResult{}}
	cfg, manifest, release, err := loadRelease(*configPath, *root, work)
	if err == nil {
		ev.ManifestHash = manifest.ManifestHash
		suite := scenarioSuite{cfg: cfg, manifest: manifest, work: work}
		for _, spec := range suite.scenarios() {
			res := suite.check(ctx, spec)
			ev.Cases[spec.name] = res
			if res.Status != "PASS" {
				err = errors.Join(err, fmt.Errorf("%s: %s", spec.name, res.Error))
			}
		}
		if *load {
			res := suite.performance(ctx)
			ev.Cases["M11"] = res
			if res.Status != "PASS" {
				err = errors.Join(err, fmt.Errorf("M11: %s", res.Error))
			}
		}
	}
	if err != nil {
		ev.Error = err.Error()
	}
	resultPath := filepath.Join(*out, "result.json")
	body, marshalErr := json.MarshalIndent(ev, "", "  ")
	if marshalErr != nil {
		return marshalErr
	}
	if writeErr := os.WriteFile(resultPath, append(body, '\n'), 0o600); writeErr != nil {
		return writeErr
	}
	fmt.Println(resultPath)
	if err != nil {
		return err
	}
	if *serve {
		suite := scenarioSuite{cfg: cfg, manifest: manifest, work: work}
		return suite.serve(ctx, release, *out)
	}
	return nil
}

func loadRelease(configPath, root, work string) (config.Config, corpus.Manifest, string, error) {
	cfg, err := config.Load(configPath)
	if err != nil {
		return cfg, corpus.Manifest{}, root, err
	}
	if root == "" {
		root = filepath.Join(work, "release")
		if _, err := corpus.Generate(cfg, root); err != nil {
			return cfg, corpus.Manifest{}, root, err
		}
	}
	manifest, err := corpus.ReadManifest(filepath.Join(root, "corpus-manifest.json"))
	if err != nil {
		return cfg, manifest, root, err
	}
	_, err = corpus.PreflightRelease(cfg, root)
	return cfg, manifest, root, err
}

func separateEvidence(root, out string) error {
	release, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	evidenceDir, err := filepath.EvalSymlinks(filepath.Dir(out))
	if err != nil {
		return err
	}
	release, err = filepath.Abs(release)
	if err != nil {
		return err
	}
	evidenceDir, err = filepath.Abs(evidenceDir)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(release, filepath.Join(evidenceDir, filepath.Base(out)))
	if err == nil && filepath.IsLocal(rel) {
		return errors.New("evidence directory must be outside the release")
	}
	return nil
}
