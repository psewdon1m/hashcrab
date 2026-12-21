package main

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/twins"
	"gopkg.in/yaml.v3"
)

func linuxArchive(cfg config.Config, out, image string, first twins.Manifest) error {
	temp, err := os.MkdirTemp("", "hashcrab-twins-archive-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	binary := filepath.Join(temp, "hashcrab")
	build := exec.Command("go", "build", "-mod=readonly", "-trimpath", "-o", binary, "./cmd/hashcrab")
	build.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	if raw, err := build.CombinedOutput(); err != nil {
		return errors.New("Linux cross-build: " + string(raw))
	}
	archiveCfg := cfg
	archiveCfg.Content.Directory = "editorial"
	archiveCfg.Twins.Plan = "twin-plan.json"
	archiveCfg.Database.Path = "runtime/local.sqlite"
	archiveCfg.Paths.Generated = "release"
	archiveCfg.Paths.RawLog = "runtime/edge.ndjson"
	archiveCfg.Paths.BackupDir = "runtime/backups"
	archiveCfg.Paths.SafetyState = "runtime/safety.json"
	data, err := yaml.Marshal(archiveCfg)
	if err != nil {
		return err
	}
	file := filepath.Join(temp, "config.yaml")
	if err = os.WriteFile(file, data, 0640); err != nil {
		return err
	}
	inputs := map[string]string{"hashcrab": binary, "config.yaml": file, "twin-plan.json": cfg.Twins.Plan}
	for _, name := range []string{
		"deploy/install-twins.sh", "deploy/preflight-twins.sh", "deploy/twins-switch.sh", "deploy/logrotate/hashcrab-twins",
		"deploy/twins-systemd/hashcrab-twins-edge.service", "deploy/twins-systemd/hashcrab-twins-reader.service",
		"deploy/twins-systemd/hashcrab-twins-control.service", "deploy/twins-systemd/hashcrab-twins-intake.service",
		"deploy/twins-systemd/hashcrab-twins-intake.timer",
		"deploy/twins-systemd/hashcrab-twins-monitor.service", "deploy/twins-systemd/hashcrab-twins-monitor.timer",
		"deploy/twins-systemd/hashcrab-twins-daily.service", "deploy/twins-systemd/hashcrab-twins-daily.timer",
	} {
		inputs[name] = name
	}
	names, err := os.ReadDir(cfg.Content.Directory)
	if err != nil {
		return err
	}
	for _, name := range names {
		switch name.Name() {
		case "directions.json", "records.json", "sources.json", "review-receipts.json", "similarity-decisions.json":
			inputs["editorial/"+name.Name()] = filepath.Join(cfg.Content.Directory, name.Name())
		}
	}
	pkg := filepath.Join(out, "hashcrab-twins-linux-amd64.tar.gz")
	if err = tarGzip(pkg, inputs); err != nil {
		return err
	}
	unpacked := filepath.Join(out, "archive-unpacked")
	if err = os.Mkdir(unpacked, 0750); err != nil {
		return err
	}
	tls := filepath.Join(temp, "tls")
	if err = os.Mkdir(tls, 0700); err != nil {
		return err
	}
	if _, err = localCert(tls, first); err != nil {
		return err
	}
	// The workspace and dependency cache are deliberately absent from this run.
	owner := fixtureDockerUser()
	extract := append([]string{"run", "--pull", "never", "--rm", "--network", "none"}, owner...)
	_, err = command("", "docker", append(extract,
		"--mount", "type=bind,source="+pkg+",target=/package.tar.gz,readonly",
		"--mount", "type=bind,source="+unpacked+",target=/out",
		"--entrypoint", "/bin/sh", image, "-ec", `cd /out && tar -xzf /package.tar.gz && ./hashcrab generate --config config.yaml --out release >/dev/null && ./hashcrab preflight --config config.yaml --root release > verification.json`)...)
	if err != nil {
		return err
	}
	verification, err := os.ReadFile(filepath.Join(unpacked, "verification.json"))
	if err != nil {
		return err
	}
	var v twins.Verification
	if err = json.Unmarshal(verification, &v); err != nil {
		return err
	}
	if v.Manifest != first.Hash {
		return errors.New("Linux archive produced a different release")
	}
	install := append([]string{"run", "--pull", "never", "--rm", "--network", "none"}, owner...)
	_, err = command("", "docker", append(install,
		"--mount", "type=bind,source="+unpacked+",target=/out",
		"--mount", "type=bind,source="+tls+",target=/tls,readonly",
		"--entrypoint", "/bin/bash", "golang:1.27-bookworm", "-ec", `
cd /out
printf '%s\n' 'local-ownership-fixture' > /tmp/mock-index.txt
bash deploy/install-twins.sh --stage config.yaml /tmp/twins-installed /tls/cert.pem /tls/key.pem 8443 /tmp/mock-index.txt
stack=/tmp/twins-installed
test "$(wc -l < "$stack/public.hosts")" -eq 4
test "$(wc -l < "$stack/agent.hosts")" -eq 2
test "$(wc -l < "$stack/control.hosts")" -eq 1
grep -Fq "access_log $stack/logs/edge.ndjson twins " "$stack/nginx.conf"
grep -Fq "alias $stack/inputs/indexnow.txt;" "$stack/nginx.conf"
"$stack/bin/hashcrab" preflight --config "$stack/config.yaml" > installed-verification.json
cp "$stack/roles.json" installed-roles.json
cp -R "$stack/current/." "$stack/releases/candidate"
bash deploy/twins-switch.sh "$stack/bin/hashcrab" "$stack/config.yaml" "$stack/releases" "$stack/releases/candidate" "$stack/current"
printf '%s\n' damaged >> "$stack/releases/initial/hosts/$(head -n1 "$stack/public.hosts")/index.html"
if bash deploy/twins-switch.sh "$stack/bin/hashcrab" "$stack/config.yaml" "$stack/releases" "$stack/releases/initial" "$stack/current"; then exit 1; fi
test "$(readlink "$stack/current")" = "$stack/releases/candidate"
cp -R "$stack/releases/candidate/." "$stack/releases/recovered"
bash deploy/twins-switch.sh "$stack/bin/hashcrab" "$stack/config.yaml" "$stack/releases" "$stack/releases/recovered" "$stack/current"
test "$(readlink "$stack/current")" = "$stack/releases/recovered"
sed '/^    mcp_enabled:/a\    legacy_routes:\n        - previous_path: /articles/withdrawn-activation-fixture/\n          previous_id: withdrawn-activation-fixture' "$stack/config.yaml" > "$stack/changed.yaml"
"$stack/bin/hashcrab" generate --config "$stack/changed.yaml" --out "$stack/releases/changed" >/dev/null
if bash deploy/twins-switch.sh "$stack/bin/hashcrab" "$stack/changed.yaml" "$stack/releases" "$stack/releases/changed" "$stack/current" > release-comparison.json; then exit 1; fi
test "$(readlink "$stack/current")" = "$stack/releases/recovered"
approval=$(sed -n 's/^  "approvalSha256": "\([a-f0-9]*\)".*/\1/p' release-comparison.json)
test "${#approval}" -eq 64
bash deploy/twins-switch.sh "$stack/bin/hashcrab" "$stack/changed.yaml" "$stack/releases" "$stack/releases/changed" "$stack/current" "$approval" >/dev/null
test "$(readlink "$stack/current")" = "$stack/releases/changed"
`)...)
	if err != nil {
		return err
	}
	var installed twins.Verification
	installedRaw, err := os.ReadFile(filepath.Join(unpacked, "installed-verification.json"))
	if err != nil {
		return err
	}
	if err = json.Unmarshal(installedRaw, &installed); err != nil || installed.Manifest != first.Hash {
		return errors.New("installed profile differs from the verified archive")
	}
	var comparison twins.ReleaseComparison
	if err = readEvidence(unpacked, "release-comparison.json", &comparison); err != nil {
		return err
	}
	if comparison.Previous != first.Hash || comparison.Candidate == first.Hash || len(comparison.Hosts) != 7 {
		return errors.New("incomplete activation comparison")
	}
	if err = writeJSON(out, "release-comparison.json", comparison); err != nil {
		return err
	}
	raw, err := os.ReadFile(pkg)
	if err != nil {
		return err
	}
	return writeJSON(out, "linux-archive.json", map[string]any{"sha256": twins.Digest(raw), "verification": v, "installation": installed, "roles": map[string]int{"public": 4, "agent": 2, "control": 1}, "rollback": true, "failedActivationPreservedActive": true})
}
func tarGzip(output string, inputs map[string]string) error {
	f, err := os.Create(output)
	if err != nil {
		return err
	}
	g := gzip.NewWriter(f)
	t := tar.NewWriter(g)
	defer f.Close()
	defer g.Close()
	defer t.Close()
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		source, err := os.Open(inputs[name])
		if err != nil {
			return err
		}
		info, err := source.Stat()
		if err != nil {
			source.Close()
			return err
		}
		mode := int64(0644)
		if name == "hashcrab" {
			mode = 0755
		}
		if err = t.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: info.Size(), Typeflag: tar.TypeReg}); err != nil {
			source.Close()
			return err
		}
		_, err = io.Copy(t, source)
		if err = errors.Join(err, source.Close()); err != nil {
			return err
		}
	}
	return errors.Join(t.Close(), g.Close(), f.Close())
}
