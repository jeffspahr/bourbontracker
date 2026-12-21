package abc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestExhaustedStoreRetriesRejectPartialInventory(t *testing.T) {
	for _, tc := range []struct{ status, attempts int }{
		{400, 1}, {403, 1}, {404, 1}, {429, 5}, {503, 5},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := map[string]int{}
				stubHTTP(t, func(r *http.Request) (*http.Response, error) {
					store := r.URL.Query().Get("storeNumbers")
					calls[store]++
					if store == "2" {
						return response(tc.status, "unavailable"), nil
					}
					return response(200, `{"products":[{"productId":"P","storeInfo":{"quantity":7,"storeId":1}}]}`), nil
				})
				tr := testTracker([]string{"1", "2", "3"})
				items, err := tr.Track()
				if err == nil || items != nil || calls["2"] != tc.attempts || calls["3"] != 0 {
					t.Fatalf("incomplete inventory accepted: items=%v err=%v calls=%v", items, err, calls)
				}
			})
		})
	}
}

func TestStoreRecoversWithinRetryBudget(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		header     string
		networkErr error
		wait       time.Duration
	}{
		{"rate limited", 429, "30", nil, 30 * time.Second},
		{"service unavailable", 503, "date", nil, 15 * time.Second},
		{"malformed", 429, "bad", nil, time.Second},
		{"short delay", 429, "0", nil, time.Second},
		{"timeout", 0, "", os.ErrDeadlineExceeded, time.Second},
		{"interrupted", 0, "", io.ErrUnexpectedEOF, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var starts []time.Duration
				stubHTTP(t, func(r *http.Request) (*http.Response, error) {
					starts = append(starts, time.Since(start))
					if len(starts) > 1 {
						return response(200, `{"products":[]}`), nil
					}
					if tc.networkErr != nil {
						return nil, tc.networkErr
					}
					resp := response(tc.status, "unavailable")
					header := tc.header
					if header == "date" {
						header = start.Add(tc.wait).UTC().Format(http.TimeFormat)
					}
					resp.Header = http.Header{"Retry-After": {header}}
					return resp, nil
				})
				items, err := testTracker([]string{"1"}).Track()
				if err != nil || len(items) != 0 || !reflect.DeepEqual(starts, []time.Duration{0, tc.wait}) {
					t.Fatalf("items=%v err=%v starts=%v", items, err, starts)
				}
			})
		})
	}
}

func TestBackoffResetsBetweenStores(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		stubHTTP(t, func(r *http.Request) (*http.Response, error) {
			calls++
			if calls%5 != 0 {
				return response(503, "unavailable"), nil
			}
			return response(200, `{"products":[]}`), nil
		})
		tr := testTracker([]string{"1", "2", "3", "4", "5"})
		tr.config = tracker.DefaultConfig()
		_, stats, err := tr.TrackWithStats(context.Background())
		if stats.Requests != 25 || stats.Retries != 20 || stats.Unavailable != 20 || stats.Cooldown != 0 {
			t.Fatalf("stats=%+v", stats)
		}
		// Five independent 1+2+4+8s retry schedules and four 250ms gaps.
		if err != nil || calls != 25 || time.Since(start) != 76*time.Second {
			t.Fatalf("calls=%d elapsed=%v err=%v", calls, time.Since(start), err)
		}
	})
}

func TestStoreCooldownStops(t *testing.T) {
	for _, tc := range []struct {
		name, header string
		cancelAfter  time.Duration
	}{
		{"beyond deadline", "120", 0},
		{"overflow", "999999999999999999999", 0},
		{"canceled", "60", 3 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if tc.cancelAfter > 0 {
					time.AfterFunc(tc.cancelAfter, cancel)
				}
				start := time.Now()
				stubHTTP(t, func(r *http.Request) (*http.Response, error) {
					resp := response(429, "slow down")
					resp.Header = http.Header{"Retry-After": {tc.header}}
					// A failed response body must never bypass the header.
					resp.Body = io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))
					return resp, nil
				})
				items, stats, err := testTracker([]string{"1", "2"}).TrackWithStats(ctx)
				if err == nil || items != nil || stats.Requests != 1 || stats.Retries != 0 || stats.RateLimited != 1 || stats.Cooldown != tc.cancelAfter || time.Since(start) != tc.cancelAfter {
					t.Fatalf("items=%v stats=%+v elapsed=%v err=%v", items, stats, time.Since(start), err)
				}
				if tc.cancelAfter > 0 && !errors.Is(err, context.Canceled) {
					t.Fatalf("lost cancellation: %v", err)
				}
			})
		})
	}
}

func TestStoreRetriesInterruptedRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		stubHTTP(t, func(r *http.Request) (*http.Response, error) {
			calls++
			resp := response(200, `{"products":[]}`)
			if calls == 1 {
				resp.Body = io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))
			}
			return resp, nil
		})
		start := time.Now()
		_, err := testTracker([]string{"1"}).Track()
		if err != nil || calls != 2 || time.Since(start) != time.Second {
			t.Fatalf("calls=%d elapsed=%v err=%v", calls, time.Since(start), err)
		}
	})
}

func TestNonexistentStoreDoesNotBlockActiveStores(t *testing.T) {
	body, err := os.ReadFile("testdata/nonexistent-store.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, stores := range [][]string{{"325", "1", "3"}, {"1", "325", "3"}, {"1", "3", "325"}} {
		t.Run(strings.Join(stores, ","), func(t *testing.T) {
			calls := map[string]int{}
			stubHTTP(t, func(r *http.Request) (*http.Response, error) {
				store := r.URL.Query().Get("storeNumbers")
				calls[store]++
				if store == "325" {
					return response(400, string(body)), nil
				}
				return response(200, `{"products":[{"productId":"P","storeInfo":{"quantity":7}}]}`), nil
			})
			items, err := testTracker(stores).Track()
			if err != nil || len(items) != 2 || !reflect.DeepEqual(calls, map[string]int{"1": 1, "325": 1, "3": 1}) {
				t.Fatalf("items=%v err=%v calls=%v", items, err, calls)
			}
			for _, item := range items {
				if item.StoreURL != "https://www.abc.virginia.gov/stores/"+item.StoreID {
					t.Errorf("incorrect store URL: %s", item.StoreURL)
				}
				if item.StoreID == "325" {
					t.Fatal("nonexistent store produced inventory")
				}
			}
		})
	}
}

func TestPaddedNonexistentStoreResponse(t *testing.T) {
	body, err := os.ReadFile("testdata/nonexistent-store-78.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !IsNonexistentStore(400, body, "78") {
		t.Fatal("did not recognize store 078 for requested store 78")
	}
	if IsNonexistentStore(400, body, "77") || IsNonexistentStore(503, body, "78") ||
		IsNonexistentStore(400, []byte("No Store exists for store number '0078'"), "78") {
		t.Fatal("accepted an unverified store response")
	}
}

func TestNonexistentStoreResponseMustBeExact(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		want       bool
	}{
		{"verified response", "No Store exists for store number &#39;325&#39;", 400, true},
		{"plain text", "No Store exists for store number '325'", 400, true},
		{"whitespace", "\nNo Store exists for store number &#39;325&#39;\r\n", 400, true},
		{"different store", "No Store exists for store number &#39;32&#39;", 400, false},
		{"missing store", "No Store exists", 400, false},
		{"unknown 400", "Invalid product code", 400, false},
		{"empty 400", "", 400, false},
		{"HTML page", "<html>No Store exists for store number &#39;325&#39;</html>", 400, false},
		{"extra message", "No Store exists for store number &#39;325&#39;: service unavailable", 400, false},
		{"server failure", "No Store exists for store number &#39;325&#39;", 503, false},
		{"rate limited", "No Store exists for store number &#39;325&#39;", 429, false},
		{"not found", "No Store exists for store number &#39;325&#39;", 404, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsNonexistentStore(tc.status, []byte(tc.body), "325"); got != tc.want {
				t.Fatalf("recognized=%v want=%v", got, tc.want)
			}
			if !tc.want {
				synctest.Test(t, func(t *testing.T) {
					stubHTTP(t, func(r *http.Request) (*http.Response, error) { return response(tc.status, tc.body), nil })
					if items, err := testTracker([]string{"325"}).Track(); err == nil || items != nil {
						t.Fatalf("unverified store response accepted: items=%v err=%v", items, err)
					}
				})
			}
		})
	}
}

func TestAllStoresMissingRejectsEmptySnapshot(t *testing.T) {
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		return response(400, "No Store exists for store number '"+r.URL.Query().Get("storeNumbers")+"'"), nil
	})
	items, err := testTracker([]string{"1", "2"}).Track()
	if err == nil || items != nil || !strings.Contains(err.Error(), "no stores returned inventory") {
		t.Fatalf("unverified empty inventory accepted: items=%v err=%v", items, err)
	}
}

func TestNonexistentStoreAndConfirmedZeroStockCanSucceed(t *testing.T) {
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("storeNumbers") == "325" {
			return response(400, "No Store exists for store number &#39;325&#39;"), nil
		}
		return response(200, `{"products":[]}`), nil
	})
	items, err := testTracker([]string{"325", "32"}).Track()
	if err != nil || len(items) != 0 {
		t.Fatalf("confirmed zero stock rejected: items=%v err=%v", items, err)
	}
}

func TestRejectsUnrecognizedSuccessBody(t *testing.T) {
	for _, body := range []string{`{}`, `{"products":null}`, `<html>Maintenance</html>`} {
		t.Run(body, func(t *testing.T) {
			stubHTTP(t, func(r *http.Request) (*http.Response, error) { return response(200, body), nil })
			if _, err := testTracker([]string{"1"}).Track(); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
}

func stubHTTP(t *testing.T, f stubTransport) {
	t.Helper()
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = f
}

func testTracker(stores []string) *Tracker {
	// Multi-store timing is tested separately with the production configuration.
	return &Tracker{config: tracker.Config{MaxRetries: 5}, stores: stores, products: map[string]string{"P": "Fixture"}}
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestRejectsInvalidProductRows(t *testing.T) {
	for _, row := range []string{
		`{}`,
		`{"productId":"P","storeInfo":{}}`,
		`{"productId":"unknown","storeInfo":{"quantity":3}}`,
		`{"productId":"P","storeInfo":{"quantity":1,"storeId":22}}`,
		`{"productId":"P","storeInfo":{"quantity":1}},{"productId":"P","storeInfo":{"quantity":1}}`,
	} {
		stubHTTP(t, func(*http.Request) (*http.Response, error) { return response(200, `{"products":[`+row+`]}`), nil })
		if _, err := testTracker([]string{"32"}).Track(); err == nil {
			t.Errorf("accepted invalid product: %s", row)
		}
	}
}

func TestDuplicateStoreNumbers(t *testing.T) {
	file := t.TempDir() + "/stores"
	if err := os.WriteFile(file, []byte("32\n032\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := (&Tracker{}).loadStores(file); err == nil {
		t.Fatal("accepted duplicate stores")
	}
}

func TestCancelDuringFinalStore(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		cancel()
		return response(200, `{"products":[{"productId":"P","storeInfo":{"quantity":7,"storeId":1}}]}`), nil
	})
	items, stats, err := testTracker([]string{"1"}).TrackWithStats(ctx)
	if items != nil || !errors.Is(err, context.Canceled) || stats.Requests != 1 || stats.Retries != 0 {
		t.Fatalf("items=%v stats=%+v err=%v", items, stats, err)
	}
}
