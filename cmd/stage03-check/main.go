package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/store"
	"gopkg.in/yaml.v3"
)

type checkResult struct {
	Config               string                   `json:"config"`
	ManifestHash         string                   `json:"manifestHash"`
	IndexHash            string                   `json:"releaseIndexHash"`
	Releases             []corpus.PreflightResult `json:"releases"`
	Import               [3]int                   `json:"importPagesAssignmentsEligible"`
	GeneratedImport      [3]int                   `json:"preparePagesAssignmentsEligible"`
	HTTP                 []httpResult             `json:"http"`
	PackageHash          string                   `json:"archiveSha256"`
	IndependentReview    bool                     `json:"independentReview"`
	UnpackedManifestHash string                   `json:"unpackedManifestHash"`
	ChangedRelease       corpus.PreflightResult   `json:"changedRelease"`
	Passed               bool                     `json:"passed"`
	Failure              string                   `json:"failure,omitempty"`
}

func main() {
	cfg := flag.String("config", "config/lab.editorial.yaml", "release configuration")
	out := flag.String("out", "", "new evidence directory")
	image := flag.String("nginx-image", "nginx:1.28-alpine", "locally available Nginx image")
	flag.Parse()
	if err := run(*cfg, *out, *image); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(cfgPath, out, image string) (runErr error) {
	if out == "" {
		return fmt.Errorf("--out is required")
	}
	out, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	if err = os.Mkdir(out, 0o755); err != nil {
		return err
	}
	cfgPath, err = filepath.Abs(cfgPath)
	if err != nil {
		return err
	}
	result := checkResult{Config: cfgPath}
	defer func() {
		if runErr != nil {
			result.Failure = runErr.Error()
		} else {
			result.Passed = true
		}
		writeErr := writeJSON(filepath.Join(out, "result.json"), result)
		if runErr == nil {
			runErr = writeErr
		}
	}()
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	quality, qualityErr := corpus.CheckContent(cfg)
	if err := writeJSON(filepath.Join(out, "quality.json"), quality); err != nil {
		return err
	}
	if qualityErr != nil {
		return qualityErr
	}
	if cfg.Content.EffectiveMode() == "editorial" {
		if err := command("", "node", "content/scripts/prepare.cjs", "verify", cfg.Content.Directory, out); err != nil {
			return err
		}
		if err := command("", "node", "content/scripts/review-negative.cjs", cfg.Content.Directory); err != nil {
			return err
		}
		if err := command("", "node", "content/scripts/template-regression.cjs", cfg.Content.Directory,
			filepath.Join(out, "template-regressions.json")); err != nil {
			return err
		}
		result.IndependentReview = true
	}
	for _, name := range []string{"release-a", "release-b"} {
		root := filepath.Join(out, name)
		if _, err := corpus.Generate(cfg, root); err != nil {
			return err
		}
		pf, err := corpus.PreflightRelease(cfg, root)
		if err != nil {
			return err
		}
		result.Releases = append(result.Releases, pf)
	}
	first := result.Releases[0]
	if !reflect.DeepEqual(first, result.Releases[1]) {
		return fmt.Errorf("independent release checks differ")
	}
	result.ManifestHash, result.IndexHash = first.ManifestHash, first.ReleaseIndexHash
	if result.IndependentReview {
		if err := command("", "node", "content/scripts/deep-review.cjs", cfg.Content.Directory, out, out); err != nil {
			return err
		}
	}
	binary := filepath.Join(out, "hashcrab")
	goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		binary += ".exe"
		goTool += ".exe"
	}
	if err := command("", goTool, "build", "-mod=readonly", "-trimpath", "-o", binary, "./cmd/hashcrab"); err != nil {
		return err
	}
	if result.IndependentReview {
		if err := command("", "node", "content/scripts/regression-cli.cjs", binary, cfgPath, cfg.Content.Directory,
			filepath.Join(out, "regression-gates.json")); err != nil {
			return err
		}
	}
	root := filepath.Join(out, "release-a")
	if result.Import, err = importCheck(binary, cfg, out, root, false); err != nil {
		return err
	}
	if result.GeneratedImport, err = importCheck(binary, cfg, out, filepath.Join(out, "prepared-release"), true); err != nil {
		return err
	}
	if result.PackageHash, result.UnpackedManifestHash, err = bundleCheck(binary, cfg, out, first); err != nil {
		return err
	}
	changed := cfg
	changed.Sites = append([]config.SiteConfig(nil), cfg.Sites...)
	const alternate = "alternate-zone.example"
	changeParent := func(host string) string {
		label, _, _ := strings.Cut(host, ".")
		return label + "." + alternate
	}
	changed.Server.PublicBaseURL = changeParent(cfg.Server.PublicBaseURL)
	for i := range changed.Sites {
		changed.Sites[i].PublicHostname = changeParent(cfg.Sites[i].PublicHostname)
		changed.Sites[i].AgentHostname = changeParent(cfg.Sites[i].AgentHostname)
	}
	changed.Experiment.SnapshotVersion += "-alternate"
	changed.Experiment.PlannedPublishedAt = "2027-02-17T06:15:00Z"
	if err := changed.Validate(); err != nil {
		return err
	}
	changedRoot := filepath.Join(out, "release-alternate")
	m, err := corpus.Generate(changed, changedRoot)
	if err != nil {
		return err
	}
	for _, page := range m.Pages {
		if page.PublishedAt != changed.Experiment.PlannedPublishedAt {
			return fmt.Errorf("wrong publication date after reconfiguration")
		}
	}
	result.ChangedRelease, err = corpus.PreflightRelease(changed, changedRoot)
	if err != nil {
		return err
	}
	for _, probe := range []struct{ root, baseURL string }{
		{root, cfg.Server.PublicBaseURL}, {changedRoot, changed.Server.PublicBaseURL},
	} {
		http, err := probeEdge(out, probe.root, image, strings.TrimPrefix(probe.baseURL, "https://"))
		result.HTTP = append(result.HTTP, http)
		if err != nil {
			return err
		}
	}
	return nil
}

func importCheck(binary string, cfg config.Config, parent, release string, generate bool) (counts [3]int, err error) {
	dir, err := os.MkdirTemp(parent, "import-")
	if err != nil {
		return counts, err
	}
	cfg.Database.Path = filepath.Join(dir, "check.sqlite")
	cfg.Paths.Generated = release
	cfg.Paths.RawLog = filepath.Join(dir, "edge.jsonl")
	cfg.Paths.BackupDir = filepath.Join(dir, "backups")
	cfg.Paths.SafetyState = filepath.Join(dir, "safety.json")
	configPath := filepath.Join(dir, "local.yaml")
	if err = writeYAML(configPath, cfg); err != nil {
		return counts, err
	}
	if err = command("", binary, "prepare", "--config", configPath, "--root", release, fmt.Sprintf("--generate=%t", generate)); err != nil {
		return counts, err
	}
	for range 2 {
		if err = command("", binary, "import", "--config", configPath, "--manifest", filepath.Join(release, "corpus-manifest.json")); err != nil {
			return counts, err
		}
	}
	db, err := store.Open(cfg.Database.Path, cfg.Database.BusyTimeoutMS)
	if err != nil {
		return counts, err
	}
	defer db.Close()
	for index, query := range []string{"SELECT count(*) FROM pages",
		"SELECT count(*) FROM experiment_assignments", "SELECT count(*) FROM observation_window_pages WHERE eligible=1"} {
		if err = db.DB.QueryRowContext(context.Background(), query).Scan(&counts[index]); err != nil {
			return counts, err
		}
	}
	if counts != [3]int{243, 216, 216} {
		return counts, fmt.Errorf("unexpected imported counts %v", counts)
	}
	return counts, nil
}

func writeYAML(path string, value any) error {
	b, err := yaml.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o640)
}

func command(dir, tool string, args ...string) error {
	_, err := output(dir, tool, args...)
	return err
}

func output(dir, tool string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	b, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s %v: %w\n%s", tool, args, err, b)
	}
	return b, nil
}
