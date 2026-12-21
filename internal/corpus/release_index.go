package corpus

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const indexPath = "release-index.json"

type releaseIndex struct {
	Schema       string            `json:"schema"`
	Mode         string            `json:"mode"`
	ManifestHash string            `json:"manifestHash"`
	Files        map[string]string `json:"files"`
}

func collectReleaseFiles(root string) (map[string]string, error) {
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == indexPath {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("unexpected file type in release: %s", rel)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = digestBytes(data)
		return nil
	})
	return files, err
}

func writeReleaseIndex(root, manifestHash string, report QualityReport) error {
	if report.Mode == "editorial" {
		b, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		sidecar := struct {
			ManifestHash string          `json:"manifestHash"`
			Quality      json.RawMessage `json:"quality"`
		}{manifestHash, b}
		data, err := json.MarshalIndent(sidecar, "", "  ")
		if err != nil {
			return err
		}
		if _, err = writeArtifact(root, "editorial-quality.json", append(data, '\n')); err != nil {
			return err
		}
	}
	files, err := collectReleaseFiles(root)
	if err != nil {
		return err
	}
	index := releaseIndex{"hashcrab-release-index.v1", report.Mode, manifestHash, files}
	b, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}
	_, err = writeArtifact(root, indexPath, append(b, '\n'))
	return err
}

func verifyReleaseIndex(root, manifestHash, mode string) (string, error) {
	path := filepath.Join(root, indexPath)
	var index releaseIndex
	if err := readStrictJSON(path, &index); err != nil {
		return "", err
	}
	if index.Schema != "hashcrab-release-index.v1" || index.ManifestHash != manifestHash || index.Mode != mode {
		return "", fmt.Errorf("release index mode or manifest hash does not match configuration")
	}
	files, err := collectReleaseFiles(root)
	if err != nil {
		return "", err
	}
	for f, actual := range files {
		hash, ok := index.Files[f]
		if !ok {
			return "", fmt.Errorf("unexpected release file %s", f)
		}
		if hash != actual {
			return "", fmt.Errorf("release file hash mismatch: %s", f)
		}
	}
	for f := range index.Files {
		if _, ok := files[f]; !ok {
			return "", fmt.Errorf("missing release file %s", f)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return digestBytes(data), nil
}

func compareEditorialRelease(root, expected string) error {
	files, err := collectReleaseFiles(expected)
	if err != nil {
		return err
	}
	for path, hash := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			return err
		}
		if digestBytes(data) != hash {
			return fmt.Errorf("editorial output differs from accepted records: %s", path)
		}
	}
	actual, err := collectReleaseFiles(root)
	if err != nil {
		return err
	}
	for path := range actual {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("unexpected file in editorial release: %s", path)
		}
	}
	a, err := os.ReadFile(filepath.Join(root, indexPath))
	if err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(expected, indexPath))
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(a)) != strings.TrimSpace(string(b)) {
		return fmt.Errorf("editorial release index differs from accepted records")
	}
	return nil
}
