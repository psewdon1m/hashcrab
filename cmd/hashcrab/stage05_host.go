package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"
)

type fixtureRegistryTransport []byte

func (feed fixtureRegistryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(feed)), Request: req}, nil
}

func registryFixtureClient(file string) (*http.Client, error) {
	if file == "" {
		return nil, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
	if err != nil || len(data) > 4<<20 {
		return nil, errors.New("unable to read the fixture registry within 4 MiB")
	}
	return &http.Client{Transport: fixtureRegistryTransport(data)}, nil
}

// stage05MonitorClient verifies the requested hostname while dialing only the host TLS listener.
func stage05MonitorClient(port int, ca string) (*http.Client, error) {
	if port < 1 || port > 65535 || ca == "" {
		return nil, errors.New("monitor requires a valid local edge port and CA file")
	}
	pem, err := os.ReadFile(ca)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("monitor CA file contains no certificates")
	}
	dial := net.Dialer{Timeout: 3 * time.Second}
	return &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dial.DialContext(ctx, network, fmt.Sprintf("127.0.0.1:%d", port))
			}}}, nil
}
