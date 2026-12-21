// stage04-check verifies the SEO/GEO profile in local, isolated directories.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/corpus"
	"github.com/hashcrab/hashcrab/internal/twins"
	"gopkg.in/yaml.v3"
)

type check struct {
	ID       string   `json:"id"`
	Status   string   `json:"status"`
	Evidence []string `json:"evidence,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}

func main() {
	configPath := flag.String("config", "config/lab.twins.yaml", "twins configuration")
	out := flag.String("out", "", "new evidence directory")
	image := flag.String("nginx-image", "nginx:1.28-alpine", "locally available Nginx image")
	flag.Parse()
	if err := run(*configPath, *out, *image); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(configPath, out, image string) (result error) {
	if out == "" {
		return errors.New("new --out directory required")
	}
	if _, err := os.Lstat(out); !errors.Is(err, os.ErrNotExist) {
		return errors.New("evidence directory already exists")
	}
	if err := os.MkdirAll(out, 0750); err != nil {
		return err
	}
	out, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	verdict := newVerdict(out)
	defer func() { result = errors.Join(result, verdict.finish(result)) }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	root := filepath.Join(out, "release-a")
	first, err := twins.Generate(cfg, root)
	if err != nil {
		return verdict.fail("S03", err)
	}
	verify, err := twins.Verify(cfg, root)
	if err != nil {
		return verdict.fail("S04", err)
	}
	if err = writeJSON(out, "manifest-verification.json", verify); err != nil {
		return err
	}
	second, err := twins.Generate(cfg, filepath.Join(out, "release-b"))
	if err != nil {
		return verdict.fail("S03", err)
	}
	if first.Hash != second.Hash || !maps.Equal(first.Files, second.Files) {
		return verdict.fail("S03", errors.New("independent builds differ"))
	}
	if err = writeJSON(out, "determinism.json", map[string]any{"matches": true, "hash": first.Hash, "paths": len(first.Files)}); err != nil {
		return err
	}
	differences, err := os.ReadFile(filepath.Join(root, "pair-differences.json"))
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, "pair-differences.json"), differences, 0640); err != nil {
		return err
	}

	cli := filepath.Join(out, "hashcrab")
	if runtime.GOOS == "windows" {
		cli += ".exe"
	}
	if _, err = command("", "go", "build", "-mod=readonly", "-o", cli, "./cmd/hashcrab"); err != nil {
		return err
	}
	stressResult := make(chan error, 1)
	go func() { stressResult <- stressAcceptance(ctx, cli, out) }()

	suite := exec.Command("go", "test", "-mod=readonly", "-count=1", "-v", "./internal/twins", "./internal/ops", "./internal/ingest", "./cmd/hashcrab")
	suite.Env = append(os.Environ(), "HASHCRAB_TWINS_TEST_CLI="+cli)
	tests, err := suite.CombinedOutput()
	if e := os.WriteFile(filepath.Join(out, "twins-tests.txt"), tests, 0640); e != nil {
		return e
	}
	if err != nil {
		return verdict.fail("S12", errors.New("domain test suite failed; see twins-tests.txt"))
	}
	requiredTests := map[string][]string{
		"S03": {"TestPersistedPairDriftRejectsReplayMeasurementAndFreeze"},
		"S07": {"TestSEOPageMetadataUsesThePublishedInputs"},
		"S10": {"TestRetryAfterHonorsLongServerDelayAndStopsOnOverflow", "TestIndexNowLifecycleResponsesRemainLocal", "TestIndexNowRetriesWithoutReplayingAcceptedRows", "TestIndexNowOwnershipRequiresExactHTTPSKey", "TestIndexNowLeavesInterruptedBatchForReview", "TestTwinsQueueAlertsOnUncertainLiveDelivery"},
		"S11": {"TestRejectedPublicEventIsVisibleWithoutItsMarker", "TestAdmissionRejectionAndInterruptionSurviveReload"},
		"S12": {"TestPublishedPairsThroughEventIntake/provider_dependency", "TestPublishedPairsThroughEventIntake/invalid_overrides"},
		"S13": {"TestExternalInspectionResumesAndScopesStaySeparate", "TestExternalDatesUseTheProviderCalendarAndPreserveD35"},
		"S15": {"TestRetentionArchivesSanitizedFactsAndPurgesPrivate", "TestRejectedPublicEventIsVisibleWithoutItsMarker"},
		"S16": {"TestTwinsRestoreKeepsReportAndNotificationQueue", "TestTwinAvailabilityDebounceAndRecovery", "TestTwinMCPMonitorChecksPublishedSchemaAndDisablement"},
	}
	for id, names := range requiredTests {
		for _, name := range names {
			if !strings.Contains(string(tests), "--- PASS: "+name+" (") {
				return verdict.fail(id, fmt.Errorf("required regression %s did not pass", name))
			}
		}
	}
	verdict.pass("S12", "Fourteen approved scenarios and the provider-sensitivity case across intake, CLI, CSV, API and panel.", "twins-tests.txt")

	if err = previousStages(out); err != nil {
		return verdict.fail("S01", err)
	}
	verdict.pass("S01", "Accepted manifest, previous reports, editorial checks and retained M12 scenarios.", "baseline.json", "stage01/result.json", "stage03/result.json", "baseline-history.txt")
	if err = linuxArchive(cfg, out, image, first); err != nil {
		return verdict.fail("S02", err)
	}
	bundle := filepath.Join(out, "archive-unpacked")
	verdict.pass("S03", "Independent builds, packaged build and idempotent versus conflicting imports.", "determinism.json", "linux-archive.json", "twins-tests.txt")

	other, err := alternate(cfg, out)
	if err != nil {
		return verdict.fail("S02", err)
	}
	otherRoot := filepath.Join(out, "alternate")
	if _, err = twins.Generate(other, otherRoot); err != nil {
		return verdict.fail("S02", err)
	}
	if err = rejectOldHosts(cfg, otherRoot); err != nil {
		return verdict.fail("S02", err)
	}
	primary, err := edge(cfg, root, image, out, bundle)
	if err != nil {
		_ = writeJSON(out, "http-primary.json", primary)
		return verdict.fail("S05", err)
	}
	if err = writeJSON(out, "http-primary.json", primary); err != nil {
		return err
	}
	secondary, err := edge(other, otherRoot, image, "", bundle)
	if err != nil {
		_ = writeJSON(out, "http-alternate.json", secondary)
		return verdict.fail("S05", err)
	}
	if err = writeJSON(out, "http-alternate.json", secondary); err != nil {
		return err
	}
	verdict.pass("S02", "Installed package, named role validation, HTTPS in two zones and atomic rollback.", "linux-archive.json", "http-primary.json", "http-alternate.json", "twins-tests.txt")
	verdict.pass("S04", "Byte-identical bodies, approved article hashes, invalid mutations, release comparison and activation rollback.", "manifest-verification.json", "pair-differences.json", "http-primary.json", "twins-tests.txt", "linux-archive.json", "release-comparison.json")
	verdict.pass("S05", "All public HTTPS routes, conditional GET and both kinds of redirects.", "http-primary.json", "http-alternate.json")
	verdict.pass("S06", "V0 head and prohibited routes plus shared internal link graph.", "manifest-verification.json", "http-primary.json", "http-alternate.json")
	if secondary.Lifecycle != 10 {
		return verdict.fail("S07", errors.New("incomplete withdrawal and redirect fixture"))
	}
	verdict.pass("S07", "Description, actual editorial references, XML and RSS, plus moved and withdrawn URLs.", "http-alternate.json", "twins-tests.txt")
	verdict.pass("S08", "Trust links, published evidence and four extraction channels.", "manifest-verification.json", "mcp.json", "twins-tests.txt")
	mcp, err := command("", "node", "tests/stage04/mcp/run.mjs", cli, filepath.Join(out, "alternate.yaml"), otherRoot, other.Twins.PublicListen)
	if err != nil {
		return verdict.fail("S09", err)
	}
	if err = os.WriteFile(filepath.Join(out, "mcp-boundaries.json"), []byte(mcp+"\n"), 0640); err != nil {
		return err
	}
	if err = checkReaderEvidence(out); err != nil {
		return verdict.fail("S09", err)
	}
	verdict.pass("S09", "Pinned HTTP client, argument schemas, withdrawal, burst and static separation.", "mcp.json", "mcp-boundaries.json", "http-primary.json")
	if primary.IndexKeyStatus != 200 || secondary.IndexKeyStatus != 200 {
		return verdict.fail("S10", errors.New("missing successful ownership key check"))
	}
	verdict.pass("S10", "Disabled mode, HTTPS ownership, dry-run pack, bounded response transitions, retries and withdrawals.", "http-primary.json", "twins-tests.txt")
	verdict.pass("S11", "Actual Nginx logs across both zones, rejected public input, classification and window admission.", "http-primary.json", "http-alternate.json", "twins-tests.txt")
	verdict.pass("S13", "Source periods and D35, both climate URL sets, resumed quotas and separate platform scopes.", "twins-tests.txt")
	if err = panelCheck(cfg, cli, root, out); err != nil {
		return verdict.fail("S14", err)
	}
	if err = checkPanelEvidence(out); err != nil {
		return verdict.fail("S14", err)
	}
	verdict.pass("S14", "Both authenticated roles, keyboard navigation, filters, CSV, partial and stale source and closed window.", "panel.json", "panel-1440.png", "panel-390.png", "panel-closed.png")
	if !primary.ReaderLogRedacted || !primary.MarkerRedacted || !secondary.MarkerRedacted {
		return verdict.fail("S15", errors.New("privacy trace is incomplete"))
	}
	if err = checkPackagingPrivacy(out); err != nil {
		return verdict.fail("S15", err)
	}
	verdict.pass("S15", "Synthetic markers, sanitized diagnostics, private input retention and isolated archive.", "http-primary.json", "http-alternate.json", "twins-tests.txt", "archive-privacy.json")
	if err = <-stressResult; err != nil {
		return verdict.fail("S16", err)
	}
	if err = checkBrowserPerformance(out, primary, secondary); err != nil {
		return verdict.fail("S16", err)
	}
	verdict.pass("S16", "Million-event reconciliation, resumed observer, panel and reader faults, recovery and resource checks.", "stress.json", "http-primary.json", "http-alternate.json", "browser-pair.json", "twins-tests.txt", "linux-archive.json")
	return nil
}

func alternate(cfg config.Config, out string) (config.Config, error) {
	original := strings.TrimPrefix(cfg.Server.PublicBaseURL, "https://api.")
	const zone = "twins-alternate.test"
	cfg.Server.PublicBaseURL = "https://api." + zone
	cfg.Sites = slices.Clone(cfg.Sites)
	cfg.Experiment.SnapshotVersion = "editorial-twins.lifecycle-fixture.v1"
	cfg.Twins.LegacyRoutes = []config.TwinsLegacyRoute{
		{PreviousPath: "/articles/climate-local-moved/", PreviousID: "climate-local-moved", TargetPath: "/articles/site-c-albuquerque-07-shift/"},
		{PreviousPath: "/articles/climate-local-withdrawn/", PreviousID: "climate-local-withdrawn"},
	}
	for i := range cfg.Sites {
		s := &cfg.Sites[i]
		s.PublicHostname = strings.Replace(s.PublicHostname, original, zone, 1)
		s.AgentHostname = strings.Replace(s.AgentHostname, original, zone, 1)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return cfg, err
	}
	if err = os.WriteFile(filepath.Join(out, "alternate.yaml"), data, 0640); err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}
func regression(out string) error {
	cfg, err := config.Load("deploy/config/lab.production.yaml")
	if err != nil {
		return err
	}
	root := filepath.Join(out, "baseline")
	if _, err = corpus.Generate(cfg, root); err != nil {
		return err
	}
	b, err := corpus.PreflightRelease(cfg, root)
	if err != nil {
		return err
	}
	if b.ManifestHash != "fe24e691cca0f7cd4c84a71f7c144bdfddd7f0e29ca838e323bc0afea974cc8b" {
		return errors.New("previous release fingerprint changed")
	}
	return writeJSON(out, "baseline.json", b)
}
func writeJSON(out, name string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, name), append(raw, '\n'), 0640)
}
func checksums(out string) error {
	hashes, err := hashInventory(out)
	if err != nil {
		return err
	}
	file := filepath.Join(out, "SHA256SUMS")
	if err = os.WriteFile(file, []byte(hashes), 0640); err != nil {
		return err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	actual, err := hashInventory(out)
	if err != nil {
		return err
	}
	if string(data) != actual {
		return errors.New("evidence checksum inventory does not match")
	}
	return nil
}
func hashInventory(out string) (string, error) {
	var lines strings.Builder
	err := filepath.WalkDir(out, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || d.Name() == "SHA256SUMS" {
			return nil
		}
		rel, err := filepath.Rel(out, path)
		if err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		fmt.Fprintf(&lines, "%s  %s\n", hex.EncodeToString(h.Sum(nil)), filepath.ToSlash(rel))
		return nil
	})
	return lines.String(), err
}
