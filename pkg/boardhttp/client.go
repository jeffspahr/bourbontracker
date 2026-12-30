// Package boardhttp applies a common access policy to public inventory lookups.
package boardhttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/temoto/robotstxt"
)

const (
	userAgent    = "CaskWatch/1.0 (+https://github.com/jeffspahr/bourbontracker)"
	minDelay     = 2 * time.Second
	requestLimit = 64 // per new board host per process, excluding its robots.txt check

	StageRobots = "robots.txt"
	StageData   = "data"
)

// Targeted stock lookups at one public, unauthenticated URL. They do not crawl
// the site, so robots.txt path rules are not applied to these exact paths. Other
// paths and hosts follow robots.txt, and a refusal still stops the lookup.
// See docs/inventory-access.md.
var targetedLookups = map[string]string{
	"www.abc.virginia.gov": "/webapi/inventory/mystore",
}

var shared = &transport{}

// New returns a client sharing its host's request budget and cooldown with
// every board in this process. A redirect must never silently change sources.
func New() *http.Client {
	return &http.Client{
		Transport: shared,
		Timeout:   time.Minute,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

type transport struct {
	hosts sync.Map
}

type hostPolicy struct {
	busy     chan struct{}
	interval time.Duration
	limit    int
	rules    *robotstxt.Group
	next     time.Time
	requests int
	stopped  error
}

// Cooldown tells the caller when a subsequent run may next try this board.
// The current run stops immediately, even for short or invalid Retry-After values.
type Cooldown struct {
	Host   string    `json:"host"`
	Status int       `json:"status"`
	Stage  string    `json:"stage,omitempty"` // Older stops do not identify the request.
	Until  time.Time `json:"until,omitzero"`  // Zero means access was denied.
}

func (c *Cooldown) Active() bool {
	return c != nil && (c.Until.IsZero() || c.Until.After(time.Now()))
}

func (c *Cooldown) Error() string {
	target := c.Host
	switch c.Stage {
	case StageRobots:
		target += "/robots.txt"
	case StageData:
		target += " data request"
	}
	if c.Until.IsZero() {
		return fmt.Sprintf("%s returned HTTP %d. Automatic checks paused pending review", target, c.Status)
	}
	return fmt.Sprintf("%s returned HTTP %d, retry no earlier than %s", target, c.Status, c.Until.UTC().Format(time.RFC3339))
}

func cooldown(resp *http.Response, host, stage string) error {
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return &Cooldown{Host: host, Status: resp.StatusCode, Stage: stage}
	}
	raw := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if resp.StatusCode != http.StatusTooManyRequests && raw == "" {
		return nil
	}
	now := time.Now()
	until := now.Add(6 * time.Hour)
	if seconds, err := strconv.ParseUint(raw, 10, 32); err == nil || errors.Is(err, strconv.ErrRange) {
		if when := now.Add(time.Duration(seconds) * time.Second); when.After(until) {
			until = when
		}
	} else if when, err := http.ParseTime(raw); err == nil && when.After(until) {
		until = when
	}
	return &Cooldown{Host: host, Status: resp.StatusCode, Stage: stage, Until: until}
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := strings.ToLower(req.URL.Hostname())
	value, _ := t.hosts.LoadOrStore(host, &hostPolicy{busy: make(chan struct{}, 1)})
	p := value.(*hostPolicy)
	select {
	case p.busy <- struct{}{}:
	case <-req.Context().Done():
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, req.Context().Err()
	}
	release := func() { <-p.busy }
	if err := p.before(req); err != nil {
		release()
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	r := req.Clone(req.Context())
	r.Header.Set("User-Agent", userAgent)
	p.requests++
	p.next = time.Now().Add(p.interval)
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		release()
		return nil, err
	}
	if err := cooldown(resp, host, StageData); err != nil {
		p.stopped = err
		resp.Body.Close()
		release()
		return nil, err
	}
	// The transport returns as soon as headers arrive. Keep the slot until
	// the caller is done with the body, including a slow or partial download.
	resp.Body = &responseBody{ReadCloser: resp.Body, release: sync.OnceFunc(release)}
	return resp, nil
}

type responseBody struct {
	io.ReadCloser
	release func()
}

func (b *responseBody) Close() error {
	defer b.release()
	return b.ReadCloser.Close()
}

func (p *hostPolicy) before(req *http.Request) error {
	if p.stopped != nil {
		return p.stopped
	}
	if p.rules == nil {
		rules, err := readRules(req)
		if err != nil {
			p.stopped = fmt.Errorf("cannot verify robots.txt for %s: %w", req.URL.Hostname(), err)
			return p.stopped
		}
		p.rules = rules
		p.interval, p.limit = minDelay, requestLimit
		// Established sources have separate full-catalog and per-store budgets.
		switch strings.ToLower(req.URL.Hostname()) {
		case "wakeabc.com":
			p.interval, p.limit = time.Second, 5000
		case "www.abc.virginia.gov":
			p.interval, p.limit = time.Second, 1000
		}
		p.interval = max(p.interval, rules.CrawlDelay)
		p.next = time.Now().Add(p.interval)
	}
	lookup := targetedLookups[strings.ToLower(req.URL.Hostname())]
	if (lookup == "" || req.URL.Path != lookup) && !p.rules.Test(req.URL.RequestURI()) {
		return fmt.Errorf("robots.txt disallows %s on %s", req.URL.Path, req.URL.Hostname())
	}
	if p.requests >= p.limit {
		return fmt.Errorf("stopping after %d requests to %s", p.limit, req.URL.Hostname())
	}
	return wait(req.Context(), p.next)
}

func wait(ctx context.Context, next time.Time) error {
	if delay := time.Until(next); delay > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	return ctx.Err()
}

func readRules(req *http.Request) (*robotstxt.Group, error) {
	r, err := http.NewRequestWithContext(req.Context(), http.MethodGet, req.URL.Scheme+"://"+req.URL.Host+"/robots.txt", nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", userAgent)
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if err := cooldown(resp, req.URL.Hostname(), StageRobots); err != nil {
		return nil, err
	}
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusGone:
		return &robotstxt.Group{}, nil
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	const limit = 512 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit || strings.HasPrefix(strings.TrimSpace(string(body)), "<") {
		return nil, fmt.Errorf("invalid robots.txt response")
	}
	data, err := robotstxt.FromBytes(body)
	if err != nil {
		return nil, err
	}
	return data.FindGroup("CaskWatch"), nil
}
