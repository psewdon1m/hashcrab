package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
)

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o640)
}

func bundleCheck(binary string, cfg config.Config, out string, want corpus.PreflightResult) (string, string, error) {
	zipPath := filepath.Join(out, "hashcrab-local.zip")
	cfgPath := filepath.Join(out, "bundle-config.yaml")
	editorialDirectory := cfg.Content.Directory
	files := map[string]string{filepath.Base(binary): binary, "config.yaml": cfgPath}
	if cfg.Content.EffectiveMode() == "editorial" {
		cfg.Content.Directory = "editorial"
		for _, name := range []string{"directions.json", "records.json", "sources.json", "review-receipts.json", "similarity-decisions.json"} {
			p := filepath.Join(editorialDirectory, name)
			if _, err := os.Stat(p); name == "similarity-decisions.json" && errors.Is(err, os.ErrNotExist) {
				continue
			}
			files["editorial/"+name] = p
		}
	}
	cfg.Database.Path = "check.sqlite"
	cfg.Paths.Generated = "release"
	cfg.Paths.RawLog = "check.jsonl"
	cfg.Paths.BackupDir = "backups"
	cfg.Paths.SafetyState = "safety.json"
	if err := writeYAML(cfgPath, cfg); err != nil {
		return "", "", err
	}
	if err := createArchive(zipPath, files); err != nil {
		return "", "", err
	}
	verify := filepath.Join(out, "unpacked")
	if err := extractArchive(zipPath, verify); err != nil {
		return "", "", err
	}
	runner := filepath.Join(verify, filepath.Base(binary))
	if err := command(verify, runner, "generate", "--config", "config.yaml", "--out", "release"); err != nil {
		return "", "", err
	}
	raw, err := output(verify, runner, "preflight", "--config", "config.yaml", "--root", "release")
	if err != nil {
		return "", "", err
	}
	var got corpus.PreflightResult
	if err = json.Unmarshal(raw, &got); err != nil {
		return "", "", err
	}
	if got.ManifestHash != want.ManifestHash || got.ReleaseIndexHash != want.ReleaseIndexHash {
		return "", "", fmt.Errorf("archive release differs from source release")
	}
	f, err := os.Open(zipPath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	digest := sha256.New()
	if _, err = io.Copy(digest, f); err != nil {
		return "", "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), got.ManifestHash, nil
}

func createArchive(path string, files map[string]string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	w := zip.NewWriter(file)
	var writeErr error
	for name, source := range files {
		var b []byte
		b, writeErr = os.ReadFile(source)
		if writeErr != nil {
			break
		}
		var entry io.Writer
		entry, writeErr = w.Create(name)
		if writeErr != nil {
			break
		}
		if _, writeErr = entry.Write(b); writeErr != nil {
			break
		}
	}
	return errors.Join(writeErr, w.Close(), file.Close())
}

func extractArchive(path, dest string) error {
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		if !filepath.IsLocal(f.Name) {
			return fmt.Errorf("invalid archive path: %s", f.Name)
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		b, readErr := io.ReadAll(r)
		if err = errors.Join(readErr, r.Close()); err != nil {
			return err
		}
		file := filepath.Join(dest, filepath.FromSlash(f.Name))
		if err = os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			return err
		}
		mode := os.FileMode(0o640)
		if f.Name == "hashcrab" || f.Name == "hashcrab.exe" {
			mode = 0o750
		}
		if err = os.WriteFile(file, b, mode); err != nil {
			return err
		}
	}
	return nil
}
