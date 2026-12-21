package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/events"
	"github.com/hashcrab/hashcrab/internal/twins"
	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
)

func panelCheck(cfg config.Config, cli, root, out string) error {
	tmp, err := os.MkdirTemp("", "hashcrab-twins-panel-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	cfg.Database.Path = filepath.Join(tmp, "control.sqlite")
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	profile := filepath.Join(tmp, "config.yaml")
	if err = os.WriteFile(profile, data, 0600); err != nil {
		return err
	}
	const window = "browser-local"
	if _, err = command("", cli, "twins-import", "--config", profile, "--root", root, "--window", window); err != nil {
		return err
	}
	const closed = "browser-closed"
	clock, err := preparePanelWindow(cfg, cli, tmp, closed)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	address := listener.Addr().String()
	listener.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	key := make([]byte, 32)
	rand.Read(key)
	password := base64.RawURLEncoding.EncodeToString(key[:12])
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, cli, "serve", "--config", profile, "--listen", address, "--fixture-at", clock.Format(time.RFC3339))
	cmd.Env = append(os.Environ(), cfg.Security.SessionKeyEnv+"="+base64.StdEncoding.EncodeToString(key),
		cfg.Security.OwnerPasswordHashEnv+"="+string(hash), cfg.Security.ReadOnlyPasswordHashEnv+"="+string(hash))
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	var ready bool
	for range 50 {
		c, err := net.DialTimeout("tcp", address, time.Millisecond*150)
		if err == nil {
			c.Close()
			ready = true
			break
		}
		time.Sleep(time.Millisecond * 80)
	}
	if !ready {
		return errors.New("local control panel did not start")
	}
	check := exec.Command("node", "tests/stage04/mcp/browser.mjs", "panel", "http://"+address, window, "-", out)
	check.Env = append(os.Environ(), "HASHCRAB_BROWSER_PASSWORD="+password, "HASHCRAB_BROWSER_CLOSED="+closed)
	raw, err := check.CombinedOutput()
	if err != nil {
		return fmt.Errorf("browser check failed: %w: %s", err, raw)
	}
	return os.WriteFile(filepath.Join(out, "panel.json"), raw, 0640)
}

func preparePanelWindow(cfg config.Config, cli, tmp, window string) (time.Time, error) {
	cfg.Experiment.ID += "-browser"
	cfg.Experiment.SnapshotVersion += "-browser"
	root := filepath.Join(tmp, "browser-edition")
	m, err := twins.Generate(cfg, root)
	if err != nil {
		return time.Time{}, err
	}
	start, err := time.Parse(time.RFC3339, m.Published)
	if err != nil {
		return start, err
	}
	profile := filepath.Join(tmp, "browser-edition.yaml")
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		return start, err
	}
	if err = os.WriteFile(profile, raw, 0600); err != nil {
		return start, err
	}
	now := start.Format(time.RFC3339)
	parameters := []string{"--config", profile, "--window", window}
	run := func(operation string, tail ...string) (string, error) {
		return command("", cli, append(append([]string{operation}, parameters...), tail...)...)
	}
	if _, err = run("twins-import", "--root", root); err != nil {
		return start, err
	}
	a := twins.Admission{Manifest: m.Hash, Mode: "local", CheckedAt: start.Add(-time.Minute), Hosts: m.Hosts, TLS: true, Intake: true, Isolation: true, Barrier: true}
	if err = writeJSON(tmp, "admission.json", a); err != nil {
		return start, err
	}
	data, err := run("twins-admit", "--root", root, "--evidence", filepath.Join(tmp, "admission.json"), "--fixture-at", now)
	if err != nil {
		return start, err
	}
	var approved struct{ SHA256 string }
	if err = json.Unmarshal([]byte(data), &approved); err != nil {
		return start, err
	}
	if _, err = run("twins-open", "--approval", approved.SHA256, "--fixture-at", now); err != nil {
		return start, err
	}
	var first twins.Page
	for _, p := range m.Pages {
		if p.ID == m.Pairs[0].V1ID {
			first = p
			break
		}
	}
	e := events.RawEdgeEvent{Schema: events.RawSchema, RequestID: "local-ui-article", Timestamp: m.Published, SiteID: first.SiteID, Hostname: first.Host, Method: "GET", HTTPVersion: "HTTP/1.1",
		Path: first.Path, RouteClass: "content_html", Representation: "html", Status: 200, ResponseBytes: 1300, LatencyMS: 12, TrafficOrigin: "external",
		UserAgent: "Local UI exercise", SourceIP: "192.0.2.7", OriginReason: "fixture", OriginPolicyVersion: "twins-origin.v1",
		PageID: first.ID, ExperimentID: m.Experiment, EdgePolicyVersion: m.Policy, ContentSnapshotVersion: m.Snapshot, AIReferrer: "chatgpt"}
	body, err := json.Marshal(e)
	if err != nil {
		return start, err
	}
	eventFile := filepath.Join(tmp, "ui.ndjson")
	if err = os.WriteFile(eventFile, append(body, '\n'), 0600); err != nil {
		return start, err
	}
	key := make([]byte, 32)
	rand.Read(key)
	fixtureEnv := []string{cfg.Security.EncryptionKeyEnv + "=" + base64.StdEncoding.EncodeToString(key), cfg.Security.FingerprintKeyEnv + "=" + base64.StdEncoding.EncodeToString(key)}
	for _, args := range [][]string{{"ingest", "--config", profile, "--path", eventFile}, {"classify", "--config", profile}} {
		cmd := exec.Command(cli, args...)
		cmd.Env = append(os.Environ(), fixtureEnv...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return start, fmt.Errorf("panel fixture intake: %w: %s", err, out)
		}
	}
	if _, err = run("twins-freeze", "--fixture-at", start.AddDate(0, 0, 28).Format(time.RFC3339)); err != nil {
		return start, err
	}
	indexed := true
	source := twins.ExternalSnapshot{Schema: "twins-external.v1", Source: "google-inspection", Scope: "url", State: "partial", Issue: "quota", Received: start.AddDate(0, 0, 3),
		From: start.Format(time.DateOnly), Until: start.AddDate(0, 0, 2).Format(time.DateOnly), Timezone: "UTC",
		Rows: []twins.ExternalRow{{URL: first.URL(), Selected: first.URL(), Indexed: &indexed, Reason: "Indexed"}}}
	if err = writeJSON(tmp, "browser-inspection.json", source); err != nil {
		return start, err
	}
	if _, err = run("twins-external-import", "--input", filepath.Join(tmp, "browser-inspection.json")); err != nil {
		return start, err
	}
	return start.AddDate(0, 0, 30), nil
}
