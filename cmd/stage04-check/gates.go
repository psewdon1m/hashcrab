package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/stress"
	"github.com/hashcrab/hashcrab/internal/twins"
)

type verdict struct {
	root   string
	status map[string]check
}

func newVerdict(root string) *verdict {
	g := &verdict{root: root, status: map[string]check{}}
	for n := 1; n <= 17; n++ {
		id := fmt.Sprintf("S%02d", n)
		g.status[id] = check{ID: id, Status: "BLOCKED", Reason: "Prerequisite verification has not run"}
	}
	return g
}
func (g *verdict) pass(id, reason string, files ...string) {
	g.status[id] = check{ID: id, Status: "PASS", Reason: reason, Evidence: files}
}
func (g *verdict) fail(id string, err error) error {
	g.status[id] = check{ID: id, Status: "FAIL", Reason: err.Error()}
	return fmt.Errorf("%s: %w", id, err)
}
func (g *verdict) finish(runErr error) error {
	var failures []error
	for n := 1; n < 17; n++ {
		id := fmt.Sprintf("S%02d", n)
		item := g.status[id]
		if item.Status == "PASS" {
			if len(item.Evidence) == 0 {
				failures = append(failures, g.fail(id, errors.New("required evidence missing")))
			}
			for _, name := range item.Evidence {
				info, err := os.Lstat(filepath.Join(g.root, name))
				if !filepath.IsLocal(name) || err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
					failures = append(failures, g.fail(id, fmt.Errorf("required evidence missing: %s", name)))
					break
				}
			}
		}
		if g.status[id].Status != "PASS" {
			failures = append(failures, fmt.Errorf("%s %s", id, g.status[id].Status))
		}
	}
	if runErr == nil && len(failures) == 0 {
		g.pass("S17", "All required checks produced evidence and the inventory is checked.", "checks.json", "summary.json", "SHA256SUMS")
	} else {
		g.status["S17"] = check{ID: "S17", Status: "BLOCKED", Reason: "One or more prerequisite criteria did not pass"}
	}
	if err := g.write(); err != nil {
		return errors.Join(errors.Join(failures...), err)
	}
	if err := checksums(g.root); err != nil {
		fail := g.fail("S17", err)
		return errors.Join(errors.Join(failures...), fail, g.write())
	}
	return errors.Join(failures...)
}
func (g *verdict) write() error {
	all := make([]check, 0, 17)
	counts := map[string]int{"PASS": 0, "FAIL": 0, "BLOCKED": 0}
	for n := 1; n <= 17; n++ {
		item := g.status[fmt.Sprintf("S%02d", n)]
		all = append(all, item)
		counts[item.Status]++
	}
	return errors.Join(writeJSON(g.root, "checks.json", all), writeJSON(g.root, "summary.json", map[string]any{
		"schema": "twins-local-acceptance.v1", "counts": counts, "vps": "VPS_PENDING",
	}))
}
func previousStages(out string) error {
	if err := regression(out); err != nil {
		return err
	}
	raw, err := command("", "go", "test", "-mod=readonly", "-count=1", "-v", "./internal/aggregate", "./internal/report", "./internal/control", "./cmd/stage01-check", "-run", "Legacy|Historical|Freeze|Immutable|Snapshot")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(out, "baseline-history.txt"), []byte(raw+"\n"), 0640); err != nil {
		return err
	}
	old := filepath.Join(out, "stage01")
	if _, err = command("", "go", "run", "-mod=readonly", "./cmd/stage01-check", "--config", "config/lab.editorial.yaml", "--root", filepath.Join(out, "baseline"), "--out", old, "--load"); err != nil {
		return err
	}
	var report struct {
		ManifestHash string
		Cases        map[string]struct{ Status string }
	}
	if err = readEvidence(old, "result.json", &report); err != nil {
		return err
	}
	if report.ManifestHash != "fe24e691cca0f7cd4c84a71f7c144bdfddd7f0e29ca838e323bc0afea974cc8b" || len(report.Cases) < 11 {
		return errors.New("incomplete accepted editorial suite")
	}
	for _, item := range report.Cases {
		if item.Status != "PASS" {
			return errors.New("baseline case failed")
		}
	}
	_, err = command("", "go", "run", "-mod=readonly", "./cmd/stage03-check", "--config", "config/lab.editorial.yaml", "--out", filepath.Join(out, "stage03"))
	return err
}
func readEvidence(out, name string, value any) error {
	data, err := os.ReadFile(filepath.Join(out, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}
func rejectOldHosts(cfg config.Config, root string) error {
	roles, err := cfg.HostRoles()
	if err != nil {
		return err
	}
	m, err := twins.ReadManifest(root)
	if err != nil {
		return err
	}
	for _, r := range m.Routes {
		data, err := os.ReadFile(filepath.Join(root, r.File))
		if err != nil {
			return err
		}
		for _, role := range roles {
			if bytes.Contains(data, []byte(role.Host)) {
				return errors.New("the alternate release contains a previous host")
			}
		}
	}
	return nil
}

func checkReaderEvidence(out string) error {
	for _, file := range []string{"mcp.json", "mcp-boundaries.json"} {
		var reader struct {
			Publications, Fragments, Resources, ToolCount, Pagination, WithdrawnIDs, Throttled int
			Recovered                                                                          bool
		}
		if err := readEvidence(out, file, &reader); err != nil {
			return err
		}
		if reader.Publications != 72 || reader.Fragments != 270 || reader.Resources != 345 || reader.ToolCount != 4 || reader.Pagination != 7 || reader.Throttled == 0 || !reader.Recovered {
			return errors.New("reader evidence does not cover the complete published snapshot or the limiter")
		}
		if file == "mcp-boundaries.json" && reader.WithdrawnIDs != 2 {
			return errors.New("withdrawn object checks missing")
		}
	}
	return nil
}
func checkPanelEvidence(out string) error {
	var p struct {
		AnonymousAPI, Rows, CSVRows                                                                 int
		AuthenticatedRoles                                                                          []string
		Widths                                                                                      []int
		PairNavigation, EmptyTraffic, KeyboardSkip, FilteredEmpty, ClosedWindow, StalePartialSource bool
	}
	if err := readEvidence(out, "panel.json", &p); err != nil {
		return err
	}
	if p.AnonymousAPI != 401 || p.Rows != 72 || p.CSVRows != 72 || len(p.AuthenticatedRoles) != 2 || len(p.Widths) != 2 || !p.PairNavigation || !p.EmptyTraffic || !p.KeyboardSkip || !p.FilteredEmpty || !p.ClosedWindow || !p.StalePartialSource {
		return errors.New("browser acceptance evidence is incomplete")
	}
	return nil
}

func checkPackagingPrivacy(out string) error {
	f, err := os.Open(filepath.Join(out, "hashcrab-twins-linux-amd64.tar.gz"))
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	archive := tar.NewReader(gz)
	checked := 0
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.ToLower(header.Name)
		if !filepath.IsLocal(header.Name) || strings.Contains(name, "secrets") || strings.HasSuffix(name, ".ndjson") || strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".pem") || strings.HasSuffix(name, ".env") {
			return errors.New("a private runtime artifact entered the release archive")
		}
		body, err := io.ReadAll(archive)
		if err != nil {
			return err
		}
		if bytes.Contains(body, []byte("twins-privacy-marker-synthetic-7014")) {
			return errors.New("a request marker entered the release archive")
		}
		checked++
	}
	if checked == 0 {
		return errors.New("archive empty")
	}
	return writeJSON(out, "archive-privacy.json", map[string]any{"membersScanned": checked, "runtimeDataExcluded": true})
}

func stressAcceptance(ctx context.Context, cli, out string) error {
	process := exec.CommandContext(ctx, cli, "stress", "--events", "1000000")
	raw, err := process.Output()
	if err != nil {
		return err
	}
	var result stress.Result
	if err = json.Unmarshal(raw, &result); err != nil {
		return err
	}
	if result.CoreEvents < 1000000 || result.ReconciliationMismatches != 0 || result.DatabaseIntegrity != "ok" || result.Duplicates < 1 || result.IngestionFiles < 2 || !result.LockPreservedCursor || result.CopytruncateGeneration < 2 {
		return errors.New("million-event reconciliation did not meet the fixture contract")
	}
	return writeJSON(out, "stress.json", result)
}
func checkBrowserPerformance(out string, edges ...EdgeResult) error {
	var perf struct {
		ColdLoads                        int
		LatencyBudgetPassed, LCPComplete bool
	}
	if err := readEvidence(out, "browser-pair.json", &perf); err != nil {
		return err
	}
	if perf.ColdLoads != 720 || !perf.LatencyBudgetPassed || !perf.LCPComplete {
		return fmt.Errorf("incomplete browser samples: loads=%d latencyBudget=%t lcpComplete=%t", perf.ColdLoads, perf.LatencyBudgetPassed, perf.LCPComplete)
	}
	for _, edge := range edges {
		if !edge.Intake.ObserverRecovered || !edge.PanelStaticFallback || edge.Costs["v0"].Requests != 144 || edge.Costs["v1"].Requests != 144 || edge.Costs["v0"].MemoryBytes <= 0 || edge.Costs["v1"].MemoryBytes <= 0 {
			return errors.New("resource or service recovery evidence missing")
		}
	}
	if len(edges) == 0 || !edges[0].ReaderStaticFallback {
		return errors.New("reader recovery evidence missing")
	}
	return nil
}
