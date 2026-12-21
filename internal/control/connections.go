package control

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var nginxStatus = regexp.MustCompile(`^Active connections: +([0-9]+)\s+server accepts handled requests\s+[0-9]+ +[0-9]+ +[0-9]+\s+Reading: +([0-9]+) +Writing: +([0-9]+) +Waiting: +([0-9]+)$`)

type Connections struct {
	State      string     `json:"state"`
	Reason     string     `json:"reason,omitempty"`
	Scope      string     `json:"scope"`
	Active     *int       `json:"active"`
	Reading    *int       `json:"reading"`
	Writing    *int       `json:"writing"`
	Waiting    *int       `json:"waiting"`
	MeasuredAt *time.Time `json:"measuredAt"`
	CheckedAt  *time.Time `json:"checkedAt"`
}

type ConnectionMonitor struct {
	endpoint string
	client   *http.Client
	mu       sync.Mutex
	last     Connections
}

func NewConnectionMonitor(endpoint string) (*ConnectionMonitor, error) {
	m := &ConnectionMonitor{last: Connections{State: "unavailable", Reason: "Local Nginx status source is disabled", Scope: "Entire Nginx instance"}}
	if endpoint == "" {
		return m, nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() == "" {
		return nil, fmt.Errorf("Nginx status must use an HTTP loopback IP and port")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("Nginx status host must be a loopback IP")
	}
	m.endpoint = u.String()
	m.client = &http.Client{
		Timeout:       800 * time.Millisecond,
		Transport:     &http.Transport{MaxIdleConns: 2, IdleConnTimeout: 60 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return m, nil
}

func (m *ConnectionMonitor) Read(ctx context.Context, now time.Time) Connections {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.endpoint == "" || (m.last.CheckedAt != nil && now.Sub(*m.last.CheckedAt) < 29*time.Second) {
		return m.last
	}
	m.last.CheckedAt = &now
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.endpoint, nil)
	if err == nil {
		var values [4]int
		values, err = m.fetch(req)
		if err == nil {
			m.last = Connections{State: "current", Scope: "Entire Nginx instance", Active: &values[0], Reading: &values[1], Writing: &values[2], Waiting: &values[3], MeasuredAt: &now, CheckedAt: &now}
			return m.last
		}
	}
	m.last.State = "unavailable"
	if m.last.MeasuredAt != nil {
		m.last.State = "stale"
	}
	m.last.Reason = "Nginx status check failed: " + err.Error()
	return m.last
}

func (m *ConnectionMonitor) fetch(req *http.Request) ([4]int, error) {
	var value [4]int
	res, err := m.client.Do(req)
	if err != nil {
		return value, fmt.Errorf("connection or timeout")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return value, fmt.Errorf("unexpected HTTP status")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	if err != nil || len(body) > 4096 {
		return value, fmt.Errorf("invalid response length")
	}
	match := nginxStatus.FindStringSubmatch(strings.TrimSpace(string(body)))
	if match == nil {
		return value, fmt.Errorf("invalid stub_status response")
	}
	for i := range value {
		value[i], err = strconv.Atoi(match[i+1])
		if err != nil {
			return value, fmt.Errorf("invalid counter")
		}
	}
	return value, nil
}
