package wake

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

const minInterval = 750 * time.Millisecond

// One worker at a time waits for the next start. Responses can extend the
// cooldown while it sleeps, and no starts accumulate during an idle period.
type requestPacer struct {
	turn        chan struct{}
	mu          sync.Mutex
	last, until time.Time
	interval    time.Duration
	successes   int
	stats       tracker.RequestStats
}

func newRequestPacer() *requestPacer {
	return &requestPacer{turn: make(chan struct{}, 1), interval: minInterval}
}

func (p *requestPacer) wait(ctx context.Context, delay time.Duration, retry bool) error {
	// A product's own backoff must not hold up other ready products.
	// Check the shared deadline before sleeping even for the local backoff.
	ready := time.Now().Add(delay)
	p.mu.Lock()
	if p.until.After(ready) {
		ready = p.until
	}
	p.mu.Unlock()
	if err := tracker.WaitUntil(ctx, ready); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case p.turn <- struct{}{}:
	}
	defer func() { <-p.turn }()

	for {
		p.mu.Lock()
		next := p.last.Add(p.interval)
		if p.until.After(next) {
			next = p.until
		}
		now := time.Now()
		if !now.Before(next) {
			if err := ctx.Err(); err != nil {
				p.mu.Unlock()
				return err
			}
			p.last = now
			p.stats.Requests++
			if retry {
				p.stats.Retries++
			}
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()
		if err := tracker.WaitUntil(ctx, next); err != nil {
			return err
		}
	}
}

func (p *requestPacer) response(status int, serverDelay, backoff time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if status == http.StatusOK {
		if p.interval > minInterval && !now.Before(p.until) {
			p.successes++
			if p.successes == 10 {
				p.interval /= 2
				p.successes = 0
			}
		}
		return
	}
	p.successes = 0
	switch status {
	case http.StatusTooManyRequests:
		p.stats.RateLimited++
		p.interval = min(2*p.interval, 3*time.Second)
	case http.StatusServiceUnavailable:
		p.stats.Unavailable++
	}
	if status != http.StatusTooManyRequests && serverDelay <= 0 {
		return
	}

	// Count overlapping pauses only once even when several requests were in flight.
	until := now.Add(max(backoff, serverDelay))
	if until.After(p.until) {
		from := now
		if p.until.After(from) {
			from = p.until
		}
		p.stats.Cooldown += until.Sub(from)
		p.until = until
	}
}

// Called after the workers exit. A deadline or cancellation can cut a pause short.
func (p *requestPacer) summary() tracker.RequestStats {
	stats := p.stats
	stats.Cooldown -= max(0, time.Until(p.until))
	return stats
}
