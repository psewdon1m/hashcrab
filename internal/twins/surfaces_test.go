package twins

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashcrab/hashcrab/internal/config"
	"github.com/hashcrab/hashcrab/internal/store"
	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
)

// The complete acceptance run points this fixture at the built CLI. The
// package test on its own does not require a second Go build.
func checkRenderedSurfaces(t *testing.T, db *store.Store, cfg config.Config, want Measurement, wantCSV []byte) {
	t.Helper()
	binary := os.Getenv("HASHCRAB_TWINS_TEST_CLI")
	if binary == "" {
		return
	}
	var seq int
	var name, file string
	if err := db.DB.QueryRow("PRAGMA database_list").Scan(&seq, &name, &file); err != nil {
		t.Fatal(err)
	}
	cfg.Database.Path = file
	body, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(t.TempDir(), "local.yaml")
	if err = os.WriteFile(profile, body, 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "csv"} {
		data, err := exec.Command(binary, "twins-metric", "--config", profile, "--window", "test", "--format", format).CombinedOutput()
		if err != nil {
			t.Fatalf("CLI %s: %s", format, data)
		}
		if format == "json" {
			requireSameMeasurement(t, data, want)
		} else if !bytes.Equal(data, wantCSV) {
			t.Fatal("CLI CSV differs from calculated values")
		}
	}
	password := "temporary-local-fixture"
	pwdHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "serve", "--config", profile, "--listen", addr)
	cmd.Env = append(os.Environ(), cfg.Security.OwnerPasswordHashEnv+"="+string(pwdHash), cfg.Security.ReadOnlyPasswordHashEnv+"="+string(pwdHash),
		cfg.Security.SessionKeyEnv+"="+base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{79}, 32)))
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	client := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base := "http://" + addr
	var response *http.Response
	for range 60 {
		response, err = client.Get(base + "/healthz")
		if err == nil {
			response.Body.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil || response.StatusCode != 200 {
		t.Fatal("fixture control plane unavailable")
	}
	response, err = client.PostForm(base+"/login", url.Values{"username": {"readonly"}, "password": {password}})
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	cookies := response.Cookies()
	if len(cookies) != 1 {
		t.Fatal("fixture session unavailable")
	}
	get := func(route string) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+route, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookies[0])
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			t.Fatalf("%s: %d", route, response.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	requireSameMeasurement(t, get("/api/control/v1/twins?window=test"), want)
	if !bytes.Equal(get("/api/control/v1/twins?window=test&format=csv"), wantCSV) {
		t.Fatal("control API CSV differs from CLI")
	}
	rendered := html.UnescapeString(string(get("/twins?window=test")))
	for _, entry := range []string{
		fmt.Sprintf("<span>V1</span><strong>%d / 72</strong>", want.Coverage.V1),
		fmt.Sprintf("<span>V0</span><strong>%d / 72</strong>", want.Coverage.V0),
		fmt.Sprintf("<strong>%+.2f pp</strong>", want.Coverage.Delta),
		want.Coverage.Decision,
	} {
		if !strings.Contains(rendered, entry) {
			t.Fatalf("operator HTML differs for %s", entry)
		}
	}
}
func requireSameMeasurement(t *testing.T, raw []byte, want Measurement) {
	t.Helper()
	var got Measurement
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Hash != want.Hash || got.Coverage.Cells != want.Coverage.Cells || got.Coverage.Delta != want.Coverage.Delta || got.Coverage.Decision != want.Coverage.Decision || len(got.Pairs) != len(want.Pairs) {
		t.Fatalf("output differs from measured coverage: %+v", got.Coverage)
	}
}
