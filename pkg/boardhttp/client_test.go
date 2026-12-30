package boardhttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type fakeTransport func(*http.Request) *http.Response

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r), nil
}

func response(status int, text string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(text))}
}

// Use in-memory responses and virtual time only. Never contact a real board.
func withTransport(t *testing.T, f fakeTransport) {
	old, oldTransport := http.DefaultTransport, shared
	http.DefaultTransport, shared = f, &transport{}
	t.Cleanup(func() { http.DefaultTransport, shared = old, oldTransport })
}

func TestPacingAndPolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var calls []time.Duration
		withTransport(t, func(r *http.Request) *http.Response {
			if r.UserAgent() != userAgent {
				t.Errorf("unidentified request: %q", r.UserAgent())
			}
			calls = append(calls, time.Since(start))
			if r.URL.Path == "/robots.txt" {
				return response(200, "User-agent: *\nDisallow: /private\nCrawl-delay: 4\n")
			}
			return response(200, "data")
		})
		if _, err := New().Get("https://board.test/private?search=1"); err == nil {
			t.Fatal("ignored robots.txt")
		}
		first, err := New().Get("https://board.test/one")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error)
		go func() {
			second, err := New().Get("https://board.test/two")
			if err == nil {
				second.Body.Close()
			}
			done <- err
		}()
		time.Sleep(5 * time.Second)
		if len(calls) != 2 {
			t.Fatal("overlapping downloads", calls)
		}
		first.Body.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if len(calls) != 3 || calls[1] != 4*time.Second || calls[2] != 9*time.Second {
			t.Fatalf("unexpected calls %v", calls)
		}
	})
}

func TestStopWithoutRetry(t *testing.T) {
	for _, test := range []struct {
		status int
		header string
		delay  time.Duration
	}{
		{429, "", 6 * time.Hour}, {429, "bad", 6 * time.Hour}, {429, "86400", 24 * time.Hour},
		{503, "date", 48 * time.Hour}, {429, "999999999999999999999", time.Duration(1<<32-1) * time.Second},
	} {
		t.Run(test.header, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				requests := 0
				withTransport(t, func(r *http.Request) *http.Response {
					if r.URL.Path == "/robots.txt" {
						return response(404, "")
					}
					requests++
					resp := response(test.status, "slow down")
					value := test.header
					if value == "date" {
						value = time.Now().Add(48 * time.Hour).UTC().Format(http.TimeFormat)
					}
					resp.Header.Set("Retry-After", value)
					return resp
				})
				for range 2 {
					_, err := New().Get("https://board.test/stock")
					var pause *Cooldown
					if !errors.As(err, &pause) || pause.Stage != StageData || time.Until(pause.Until) != test.delay || requests != 1 {
						t.Fatalf("requests=%d, error=%v", requests, err)
					}
				}
			})
		})
	}
}

func TestTargetedLookup(t *testing.T) {
	const lookup = "https://www.abc.virginia.gov/webapi/inventory/mystore"
	synctest.Test(t, func(t *testing.T) {
		withTransport(t, func(r *http.Request) *http.Response {
			if r.URL.Path == "/robots.txt" {
				return response(200, "User-agent: *\nDisallow: /webapi/\n")
			}
			return response(200, "[]")
		})
		resp, err := New().Get(lookup + "?storeNumbers=3")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		for _, other := range []string{lookup + "/all", "https://www.abc.virginia.gov/webapi/other", "https://board.test/webapi/inventory/mystore"} {
			if _, err := New().Get(other); err == nil || !strings.Contains(err.Error(), "robots.txt disallows") {
				t.Fatalf("exception reached %s: %v", other, err)
			}
		}
	})
	// A refusal of either request still stops the lookup.
	for _, denied := range []string{"/robots.txt", "/webapi/inventory/mystore"} {
		synctest.Test(t, func(t *testing.T) {
			calls := 0
			withTransport(t, func(r *http.Request) *http.Response {
				calls++
				if r.URL.Path == denied {
					return response(403, "Forbidden")
				}
				return response(200, "User-agent: *\nDisallow: /webapi/\n")
			})
			var pause *Cooldown
			_, err := New().Get(lookup)
			before := calls
			if !errors.As(err, &pause) || !pause.Active() {
				t.Fatalf("lost refusal of %s: %v", denied, err)
			}
			if _, err = New().Get(lookup); err == nil || calls != before {
				t.Fatalf("retried after refusal of %s", denied)
			}
		})
	}
}

func TestRobotsFailure(t *testing.T) {
	for _, code := range []int{200, 301, 401, 403, 429, 503} {
		calls := 0
		withTransport(t, func(r *http.Request) *http.Response {
			calls++
			return response(code, "<html>Temporarily unavailable</html>")
		})
		for range 2 {
			_, err := New().Get("https://board.test/stock")
			if err == nil || calls != 1 {
				t.Fatalf("robots status=%d, calls=%d err=%v", code, calls, err)
			}
			if code == 401 || code == 403 || code == 429 {
				var pause *Cooldown
				if !errors.As(err, &pause) || pause.Stage != StageRobots || !strings.Contains(pause.Error(), "/robots.txt") {
					t.Fatalf("lost robots check on HTTP %d: %v", code, err)
				}
			}
		}
	}
}

func TestHostBudgetAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		withTransport(t, func(r *http.Request) *http.Response {
			calls++
			if r.URL.Path == "/robots.txt" {
				return response(404, "")
			}
			return response(200, "")
		})
		client := New()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", "https://board.test/stock", nil)
		if _, err := client.Do(req); !errors.Is(err, context.DeadlineExceeded) || calls != 1 {
			t.Fatal(err, calls)
		}
		for range requestLimit {
			r, err := client.Get("https://board.test/stock")
			if err != nil {
				t.Fatal(err)
			}
			r.Body.Close()
		}
		if _, err := New().Get("https://board.test/next"); err == nil || calls != requestLimit+1 || time.Since(start) != minDelay*requestLimit {
			t.Fatal(err, calls, time.Since(start))
		}
		r, err := client.Get("https://another.test/stock")
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
	})
}

func TestDeniedAccessStopsEveryClient(t *testing.T) {
	for _, status := range []int{401, 403} {
		synctest.Test(t, func(t *testing.T) {
			requests := 0
			withTransport(t, func(r *http.Request) *http.Response {
				if r.URL.Path == "/robots.txt" {
					return response(404, "")
				}
				requests++
				return response(status, "denied")
			})
			for range 2 {
				_, err := New().Get("https://board.test/stock")
				var pause *Cooldown
				if !errors.As(err, &pause) || pause.Stage != StageData || !pause.Active() || !pause.Until.IsZero() || requests != 1 {
					t.Fatal(err, requests)
				}
				time.Sleep(48 * time.Hour)
			}
		})
	}
}
