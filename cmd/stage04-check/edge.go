package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/twins"
	"golang.org/x/crypto/bcrypt"
)

type EdgeResult struct {
	Routes               int                  `json:"routes"`
	Bodies               int                  `json:"identicalBodies"`
	Forbidden            int                  `json:"forbidden"`
	Conditional          int                  `json:"conditional"`
	Compressed           int                  `json:"compressed"`
	Redirects            int                  `json:"redirects"`
	AgentHostFiles       int                  `json:"agentHostFiles"`
	HostMismatch         int                  `json:"hostMismatch"`
	UnknownSNIRejected   bool                 `json:"unknownSniRejected"`
	MarkerRedacted       bool                 `json:"markerRedacted"`
	ReaderStaticFallback bool                 `json:"readerStaticFallback"`
	ControlLogin         int                  `json:"controlLogin,omitempty"`
	Lifecycle            int                  `json:"lifecycleChecks,omitempty"`
	Intake               EdgeIntake           `json:"intake"`
	IndexKeyStatus       int                  `json:"indexKeyStatus"`
	ReaderLogRedacted    bool                 `json:"readerLogRedacted"`
	PanelStaticFallback  bool                 `json:"panelStaticFallback"`
	Costs                map[string]EdgeBench `json:"costs"`
}

func edge(cfg config.Config, root, image, browserOut, bundle string) (EdgeResult, error) {
	return probeEdge(cfg, root, image, browserOut, bundle, true, false)
}

func probeEdge(cfg config.Config, root, image, browserOut, bundle string, runBrowser, readinessOnly bool) (EdgeResult, error) {
	out := EdgeResult{}
	manifest, err := twins.ReadManifest(root)
	if err != nil {
		return out, err
	}
	temp, err := os.MkdirTemp("", "hashcrab-twins-edge-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(temp)
	roots, err := localCert(temp, manifest)
	if err != nil {
		return out, err
	}
	const marker = "twins-privacy-marker-synthetic-7014"
	const keyFixture = marker + "-key"
	keyFile := filepath.Join(temp, "mock-index-key.txt")
	if err = os.WriteFile(keyFile, []byte(keyFixture+"\n"), 0644); err != nil {
		return out, err
	}
	data, err := twins.NginxWithMountedKey(cfg, root, "/release", "/probe/cert.pem", "/probe/key.pem", 8443,
		keyFile, "/probe/mock-index-key.txt", "/var/log/nginx/twins-access.ndjson", "/var/log/nginx/twins-ops.ndjson")
	if err != nil {
		return out, err
	}
	data = bytes.Replace(data, []byte("error_log /dev/null crit;"), []byte("error_log /dev/stderr notice;"), 1)
	if err = os.WriteFile(filepath.Join(temp, "nginx.conf"), data, 0644); err != nil {
		return out, err
	}
	logfile := filepath.Join(temp, "edge.ndjson")
	opsfile := filepath.Join(temp, "ops.ndjson")
	if err = os.WriteFile(logfile, nil, 0666); err != nil {
		return out, err
	}
	if err = os.WriteFile(opsfile, nil, 0666); err != nil {
		return out, err
	}
	args := append([]string{"run", "--pull", "never", "--rm", "-d"}, fixtureDockerUser()...)
	args = append(args, "-p", "127.0.0.1::8443",
		"--mount", "type=bind,source="+temp+",target=/probe",
		"--mount", "type=bind,source="+root+",target=/release,readonly",
		"--mount", "type=bind,source="+logfile+",target=/var/log/nginx/twins-access.ndjson",
		"--mount", "type=bind,source="+opsfile+",target=/var/log/nginx/twins-ops.ndjson")
	if bundle != "" {
		args = append(args, "--mount", "type=bind,source="+bundle+",target=/bundle,readonly")
	}
	args = append(args, "--entrypoint", "nginx", image, "-c", "/probe/nginx.conf", "-g", "daemon off;")
	id, err := command("", "docker", args...)
	if err != nil {
		return out, err
	}
	defer command("", "docker", "stop", "--time", "2", id)
	addr, err := command("", "docker", "port", id, "8443/tcp")
	if err != nil {
		return out, err
	}
	dial := net.Dialer{}
	tr := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial.DialContext(ctx, network, addr)
	}, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Timeout: 5 * time.Second, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(host, route, method, override string, headers map[string]string) (*http.Response, []byte, error) {
		r, err := http.NewRequest(method, "https://"+host+route, nil)
		if err != nil {
			return nil, nil, err
		}
		if override != "" {
			r.Host = override
		}
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		response, err := client.Do(r)
		if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		response.Body.Close()
		return response, data, err
	}
	// A published Docker port can accept a TCP connection before its TLS upstream is ready.
	first := manifest.Routes[0]
	deadline := time.Now().Add(35 * time.Second)
	for {
		response, body, startupErr := get(first.Host, first.Path, "GET", "", nil)
		if startupErr == nil && response.StatusCode == http.StatusOK && twins.Digest(body) == manifest.Files[first.File] {
			break
		}
		if time.Now().After(deadline) {
			state := 0
			if response != nil {
				state = response.StatusCode
			}
			logs, _ := command("", "docker", "logs", "--tail", "20", id)
			return out, fmt.Errorf("nginx TLS readiness failed (status %d): %v\n%s", state, startupErr,
				strings.ReplaceAll(logs, marker, "[redacted]"))
		}
		tr.CloseIdleConnections()
		time.Sleep(200 * time.Millisecond)
	}
	if readinessOnly {
		return out, nil
	}
	v1, v0 := "", ""
	for _, role := range manifest.Hosts {
		if role.Variant == "v1" {
			v1 = role.Host
		}
		if role.Variant == "v0" {
			v0 = role.Host
		}
	}
	bodies := map[string][]byte{}
	for _, r := range manifest.Routes {
		response, raw, err := get(r.Host, r.Path, "GET", "", nil)
		if err != nil {
			return out, err
		}
		if response.StatusCode != 200 || twins.Digest(raw) != manifest.Files[r.File] {
			return out, fmt.Errorf("wrong response for %s%s (%d)", r.Host, r.Path, response.StatusCode)
		}
		if r.Format == "html" && (!strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") || response.Header.Get("Content-Language") != "en") {
			return out, fmt.Errorf("HTML headers for %s", r.Path)
		}
		for format, typ := range map[string]string{"json": "application/json", "evidence": "application/json", "markdown": "text/markdown", "text": "text/plain", "xml": "application/xml", "css": "text/css", "svg": "image/svg+xml"} {
			if r.Format == format && !strings.HasPrefix(response.Header.Get("Content-Type"), typ) {
				return out, fmt.Errorf("wrong %s MIME for %s", format, r.Path)
			}
		}
		if response.Uncompressed {
			out.Compressed++
		}
		if r.Canonical != "" && response.Header.Get("Link") != fmt.Sprintf("<%s>; rel=\"canonical\"", r.Canonical) {
			return out, fmt.Errorf("wrong canonical header for %s", r.Path)
		}
		etag := response.Header.Get("ETag")
		conditional, _, err := get(r.Host, r.Path, "GET", "", map[string]string{"If-None-Match": etag})
		if etag == "" || err != nil || conditional.StatusCode != 304 {
			return out, fmt.Errorf("conditional GET for %s %s", r.Host, r.Path)
		}
		out.Conditional++
		out.Routes++
		if r.Class == "c4c_manifest" {
			out.AgentHostFiles++
		}
		if r.Class == "content_html" && (r.Host == v1 || r.Host == v0) {
			start := bytes.Index(raw, []byte("<body>"))
			end := bytes.Index(raw, []byte("</body>"))
			if start < 0 || end <= start {
				return out, errors.New("HTML body missing")
			}
			bodies[r.Page] = raw[start : end+len("</body>")]
		}
		if r.Class == "content_html" {
			index, _, err := get(r.Host, r.Path+"index.html", "GET", "", nil)
			if err != nil || index.StatusCode != 308 || !strings.HasSuffix(index.Header.Get("Location"), r.Path) {
				return out, fmt.Errorf("index.html redirect for %s status %v", r.Path, index)
			}
			out.Redirects++
		}
	}
	for _, p := range append(manifest.Pairs, manifest.Support...) {
		if !bytes.Equal(bodies[p.V1ID], bodies[p.V0ID]) {
			return out, fmt.Errorf("different HTTPS response bodies for %s", p.Path)
		}
		out.Bodies++
	}
	reject := func(route, method string) error {
		resp, _, err := get(v0, route, method, "", nil)
		if err != nil {
			return err
		}
		if resp.StatusCode != 404 {
			return fmt.Errorf("V0 exposed %s", route)
		}
		out.Forbidden++
		return nil
	}
	for _, p := range manifest.Pairs {
		for _, id := range []string{p.V1ID, p.V0ID} {
			for _, route := range []string{"/machine/" + id + ".md", "/machine/" + id + ".json", "/api/evidence/" + id + ".json"} {
				if err = reject(route, "GET"); err != nil {
					return out, err
				}
			}
		}
	}
	for _, route := range []string{"/feed.xml", "/sitemap.xml", "/sitemap-index.xml", "/llms.txt", "/api/public/v1/openapi.json", "/api/public/v1/search", "/api/public/v1/evidence/example", "/local-index-test-key.txt", "/overview"} {
		if err = reject(route, "GET"); err != nil {
			return out, err
		}
	}
	if err = reject("/mcp", "POST"); err != nil {
		return out, err
	}
	for _, old := range manifest.LegacyRoutes {
		for _, host := range []string{v0, v1} {
			res, _, err := get(host, old.PreviousPath, "GET", "", nil)
			if err != nil {
				return out, err
			}
			if old.TargetPath == "" {
				if res.StatusCode != 410 {
					return out, errors.New("withdrawn route not gone")
				}
			} else {
				if res.StatusCode != 308 || !strings.HasSuffix(res.Header.Get("Location"), old.TargetPath) {
					return out, errors.New("moved route did not redirect to its canonical path")
				}
				target, _, err := get(host, old.TargetPath, "GET", "", nil)
				if err != nil || target.StatusCode != 200 {
					return out, errors.New("moved route destination missing")
				}
			}
			out.Lifecycle++
		}
		if old.PreviousID != "" {
			for _, path := range []string{"/machine/" + old.PreviousID + ".md", "/machine/" + old.PreviousID + ".json", "/api/evidence/" + old.PreviousID + ".json"} {
				res, _, err := get(v1, path, "GET", "", nil)
				if err != nil || res.StatusCode != 410 {
					return out, errors.New("previous machine ID still available")
				}
				out.Lifecycle++
			}
		}
	}
	mismatch, _, err := get(v1, "/", "GET", v0, nil)
	if err != nil || mismatch.StatusCode != 421 {
		return out, fmt.Errorf("Host/SNI did not reject")
	}
	out.HostMismatch = 421
	if _, _, err = get("unknown."+strings.SplitN(v1, ".", 2)[1], "/", "GET", "", nil); err == nil {
		return out, errors.New("unknown SNI accepted")
	}
	out.UnknownSNIRejected = true
	keyResponse, keyBytes, err := get(v1, "/"+keyFixture+".txt", "GET", "", nil)
	if err != nil || keyResponse.StatusCode != 200 || strings.TrimSpace(string(keyBytes)) != keyFixture {
		return out, errors.New("local ownership key not served on V1")
	}
	keyResponse, _, err = get(v0, "/"+keyFixture+".txt", "GET", "", nil)
	if err != nil || keyResponse.StatusCode != 404 {
		return out, errors.New("V0 exposed an ownership key")
	}
	out.IndexKeyStatus = 200
	bot, botBytes, err := get(v1, manifest.Pairs[0].Path+"?q="+marker, "GET", "", map[string]string{"User-Agent": "OAI-SearchBot", "Referer": "https://www.example.test/?" + marker})
	if err != nil || bot.StatusCode != 200 {
		return out, errors.New("bot request failed")
	}
	_, normal, err := get(v1, manifest.Pairs[0].Path, "GET", "", nil)
	if err != nil || !bytes.Equal(botBytes, normal) {
		return out, errors.New("bot response differs")
	}
	if _, _, err = get(v1, "/"+marker+".txt", "GET", "", nil); err != nil {
		return out, err
	}
	log, err := os.ReadFile(logfile)
	if err != nil || len(log) == 0 || bytes.Contains(log, []byte(marker)) {
		return out, errors.New("marker redaction verification failed")
	}
	out.MarkerRedacted = true
	control := ""
	for _, role := range manifest.Hosts {
		if role.Role == "control" {
			control = role.Host
		}
	}
	if bundle != "" {
		seed := make([]byte, 32)
		rand.Read(seed)
		password, err := bcrypt.GenerateFromPassword(seed, bcrypt.MinCost)
		if err != nil {
			return out, err
		}
		session := base64.StdEncoding.EncodeToString(seed)
		if _, err = command("", "docker", "exec", "-d", "-w", "/tmp",
			"-e", cfg.Security.SessionKeyEnv+"="+session,
			"-e", cfg.Security.OwnerPasswordHashEnv+"="+string(password),
			"-e", cfg.Security.ReadOnlyPasswordHashEnv+"="+string(password),
			id, "/bin/sh", "-c", `echo $$ >/tmp/twins-control.pid; exec /bundle/hashcrab serve --config /bundle/config.yaml`); err != nil {
			return out, err
		}
		for range 50 {
			probe, _, err := get(control, "/login", "GET", "", nil)
			if err == nil && probe.StatusCode == 200 {
				out.ControlLogin = 200
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if out.ControlLogin != 200 {
			return out, errors.New("control SNI did not reach the authenticated control host")
		}
		if _, err = command("", "docker", "exec", id, "/bin/sh", "-ec", `kill "$(cat /tmp/twins-control.pid)"`); err != nil {
			return out, err
		}
		for range 25 {
			response, _, err := get(control, "/login", "GET", "", nil)
			if err == nil && response.StatusCode == 502 {
				for _, host := range []string{v0, v1} {
					static, _, err := get(host, manifest.Pairs[0].Path, "GET", "", nil)
					if err != nil || static.StatusCode != 200 {
						return out, errors.New("panel failure affected article serving")
					}
				}
				out.PanelStaticFallback = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !out.PanelStaticFallback {
			return out, errors.New("panel fault or static fallback not observed")
		}
	}
	if bundle != "" && browserOut != "" {
		if _, err = command("", "docker", "exec", "-d", id, "/bin/sh", "-c", `echo $$ > /tmp/twins-reader.pid; exec /bundle/hashcrab twins-reader --config /bundle/config.yaml --root /release 2>/tmp/twins-reader.log`); err != nil {
			return out, err
		}
		online := false
		lastStatus := 0
		for range 250 {
			probe, _, e := get(v1, "/mcp", "GET", "", nil)
			if e == nil {
				lastStatus = probe.StatusCode
			}
			if e == nil && probe.StatusCode == 405 {
				online = true
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !online {
			diagnostic, _ := command("", "docker", "exec", id, "/bin/cat", "/tmp/twins-reader.log")
			return out, fmt.Errorf("local reader did not become ready, last HTTPS status %d: %s", lastStatus, strings.ReplaceAll(diagnostic, marker, "[redacted]"))
		}
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			return out, err
		}
		mcp, err := command("", "node", "tests/stage04/mcp/check.mjs", "https://"+v1+":"+port+"/mcp", filepath.Join(root, twins.CatalogFile), filepath.Join(temp, "cert.pem"))
		if err != nil {
			return out, err
		}
		if err = os.WriteFile(filepath.Join(browserOut, "mcp.json"), []byte(mcp+"\n"), 0640); err != nil {
			return out, err
		}
		readerLog, err := command("", "docker", "exec", id, "/bin/cat", "/tmp/twins-reader.log")
		if err != nil || readerLog == "" || strings.Contains(readerLog, marker) {
			return out, errors.New("reader diagnostics failed marker redaction")
		}
		out.ReaderLogRedacted = true
		if _, err = command("", "docker", "exec", id, "/bin/sh", "-ec", `kill "$(cat /tmp/twins-reader.pid)"`); err != nil {
			return out, err
		}
		for _, route := range []string{"/", "/sitemap.xml", "/llms.txt", manifest.Pairs[0].Path} {
			resp, _, err := get(v1, route, "GET", "", nil)
			if err != nil || resp.StatusCode != 200 {
				return out, errors.New("static data failed after reader stop")
			}
		}
		out.ReaderStaticFallback = true
	}
	var benchPaths []string
	for range 2 {
		for _, pair := range manifest.Pairs {
			benchPaths = append(benchPaths, pair.Path)
		}
	}
	out.Costs = map[string]EdgeBench{}
	for v, host := range map[string]string{"v0": v0, "v1": v1} {
		cost, err := measureEdge(id, host, benchPaths, func(host, route string) (int, int, error) {
			res, body, err := get(host, route, "GET", "", map[string]string{"Accept-Encoding": "gzip"})
			if err != nil {
				return 0, 0, err
			}
			return res.StatusCode, len(body), nil
		})
		if err != nil {
			return out, err
		}
		out.Costs[v] = cost
	}
	out.Intake, err = checkEdgeIntake(cfg, root, temp, logfile, opsfile, manifest)
	if err != nil {
		return out, err
	}
	for _, file := range []string{logfile, opsfile} {
		current, err := os.ReadFile(file)
		if err != nil || bytes.Contains(current, []byte(marker)) {
			return out, errors.New("marker reached an edge log")
		}
	}
	if browserOut != "" && runBrowser {
		raw, err := command("", "node", "tests/stage04/mcp/browser.mjs", "pair", "https://"+addr, v1, filepath.Join(root, twins.ManifestFile), browserOut)
		if err != nil {
			_ = writeJSON(browserOut, "browser-pair.json", map[string]string{"error": err.Error()})
		} else if err = os.WriteFile(filepath.Join(browserOut, "browser-pair.json"), []byte(raw+"\n"), 0640); err != nil {
			return out, err
		}
	}
	return out, nil
}
func command(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s failed: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}
func localCert(out string, m twins.Manifest) (*x509.CertPool, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "HashCrab local check"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, h := range m.Hosts {
		cert.DNSNames = append(cert.DNSNames, h.Host)
	}
	encoded, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	raw := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: encoded})
	if err = os.WriteFile(filepath.Join(out, "cert.pem"), raw, 0644); err != nil {
		return nil, err
	}
	if err = os.WriteFile(filepath.Join(out, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0600); err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return nil, errors.New("invalid TLS fixture")
	}
	return roots, nil
}
