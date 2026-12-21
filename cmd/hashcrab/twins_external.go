package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/hashcrab/hashcrab/internal/twins"
)

type searchConsoleTransport struct{ credential string }

func (t searchConsoleTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != "https" || request.URL.Host != "searchconsole.googleapis.com" {
		return nil, errors.New("only the Search Console API may receive credentials")
	}
	request = request.Clone(request.Context())
	request.Header.Set("Authorization", "Bearer "+t.credential)
	return http.DefaultTransport.RoundTrip(request)
}
func fetchTwinsExternal(config, window, source, from, until, zone, properties string, quota int) error {
	token := os.Getenv("HASHCRAB_GOOGLE_ACCESS_TOKEN")
	if token == "" || properties == "" || window == "" {
		return errors.New("a window, property map and Search Console credentials are required")
	}
	file, err := os.Open(properties)
	if err != nil {
		return err
	}
	defer file.Close()
	var scopes map[string]string
	if err = json.NewDecoder(io.LimitReader(file, 8192)).Decode(&scopes); err != nil || len(scopes) != 2 {
		return errors.New("provide a property for each climate host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cfg, db, err := openConfigured(ctx, config)
	if err != nil {
		return err
	}
	defer db.Close()
	if !cfg.IsTwins() {
		return errors.New("twins profile required")
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: searchConsoleTransport{token}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s, hash, err := twins.ReadGoogle(ctx, db.DB, window, twins.ExternalSnapshot{Source: source, From: from, Until: until, Timezone: zone, Received: time.Now().UTC()},
		twins.GoogleExternal{InspectionEndpoint: "https://searchconsole.googleapis.com/v1/urlInspection/index:inspect", AnalyticsBase: "https://searchconsole.googleapis.com/webmasters/v3/sites", Properties: scopes, Quota: quota}, client)
	if err != nil {
		return err
	}
	return printJSON(map[string]any{"sha256": hash, "state": s.State, "observations": len(s.Rows)})
}
