package tracker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// RequestStats counts actual starts (including retries) during a regional scan.
// Cooldown is elapsed time under a rate limit or server-requested pause.
type RequestStats struct {
	Requests, Retries, RateLimited, Unavailable int
	Cooldown                                    time.Duration
}

// RetryAfter accepts delay seconds or an HTTP-date. An overflowing number
// saturates far beyond the lookup deadline instead of allowing an early retry.
func RetryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	if seconds, err := strconv.ParseUint(header, 10, 32); err == nil || errors.Is(err, strconv.ErrRange) {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(header); err == nil {
		return max(0, time.Until(date))
	}
	return 0
}

func TransientStatus(status int) bool {
	switch status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

func TransientNetworkError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout() ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// WaitUntil never shortens a server pause to fit a lookup budget.
func WaitUntil(ctx context.Context, next time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !next.Before(deadline) {
		return fmt.Errorf("retry delay of %v exceeds lookup deadline", time.Until(next).Round(time.Millisecond))
	}
	if wait := time.Until(next); wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return ctx.Err()
}
