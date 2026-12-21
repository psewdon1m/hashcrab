package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/twins"
)

func TestCapturedHTTPSFixture(t *testing.T) {
	kit := os.Getenv("HASHCRAB_TWINS_EDGE_FIXTURE")
	if kit == "" {
		t.Skip("the independent local replay uses an already unpacked fixture")
	}
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// The SDK scripts are referenced relative to the project root.
	t.Chdir("../..")
	observed, err := probeEdge(cfg, filepath.Join(kit, "release-a"), "nginx:1.28-alpine", t.TempDir(), filepath.Join(kit, "archive-unpacked"), false, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("replayed HTTPS with intake=%+v and costs=%+v", observed.Intake, observed.Costs)
}

func TestEdgeHTTPSStartup(t *testing.T) {
	if os.Getenv("HASHCRAB_TWINS_EDGE_STARTUP") != "1" {
		t.Skip("test requires a local Docker Nginx image")
	}
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "published")
	if _, err = twins.Generate(cfg, root); err != nil {
		t.Fatal(err)
	}
	if _, err = probeEdge(cfg, root, "nginx:1.28-alpine", "", "", false, true); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveReplayFixture(t *testing.T) {
	kit := os.Getenv("HASHCRAB_TWINS_ARCHIVE_FIXTURE")
	if kit == "" {
		t.Skip("archive replay uses an already built source release")
	}
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir("../..")
	m, err := twins.ReadManifest(filepath.Join(kit, "release-a"))
	if err != nil {
		t.Fatal(err)
	}
	if err = linuxArchive(cfg, t.TempDir(), "nginx:1.28-alpine", m); err != nil {
		t.Fatal(err)
	}
}

func TestPanelReplayFixture(t *testing.T) {
	kit := os.Getenv("HASHCRAB_TWINS_PANEL_FIXTURE")
	if kit == "" {
		t.Skip("panel replay uses an already built fixture")
	}
	cfg, err := config.Load("../../config/lab.twins.yaml")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir("../..")
	cli := filepath.Join(kit, "hashcrab")
	if _, err = os.Stat(cli); os.IsNotExist(err) {
		cli += ".exe"
	}
	out := t.TempDir()
	if err = panelCheck(cfg, cli, filepath.Join(kit, "release-a"), out); err != nil {
		t.Fatal(err)
	}
	if err = checkPanelEvidence(out); err != nil {
		t.Fatal(err)
	}
}
