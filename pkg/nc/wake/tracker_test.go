package wake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTrackSelection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   bool
		codes []string
		want  map[string]int
	}{
		{"default all", false, nil, map[string]int{"A": 1, "B": 1}},
		{"explicit nil", true, nil, map[string]int{}},
		{"explicit empty", true, []string{}, map[string]int{}},
		{"subset", true, []string{"B"}, map[string]int{"B": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			calls := map[string]int{}
			tr := &Tracker{products: map[string]NCProduct{"A": {}, "B": {}}, client: &http.Client{Transport: stubTransport(func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil {
					return nil, err
				}
				code := r.Form.Get("productSearch")
				mu.Lock()
				calls[code]++
				mu.Unlock()
				return response(200, noMatchHTML), nil
			})}}
			if tc.set {
				tr.SetProductsToTrack(tc.codes)
			}
			items, err := tr.Track()
			if err != nil || len(items) != 0 {
				t.Fatalf("items=%v err=%v", items, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if !reflect.DeepEqual(calls, tc.want) {
				t.Fatalf("calls=%v want=%v", calls, tc.want)
			}
		})
	}
}

func TestTrackRejectsUnknownSelection(t *testing.T) {
	tr := &Tracker{products: map[string]NCProduct{"A": {}}}
	tr.SetProductsToTrack([]string{"missing"})
	if _, err := tr.Track(); err == nil {
		t.Fatal("unknown selection succeeded")
	}
}

func lookupTracker(codes []string, transport stubTransport) *Tracker {
	products := make(map[string]NCProduct)
	for _, code := range codes {
		products[code] = NCProduct{NCCode: code}
	}
	return &Tracker{products: products, client: &http.Client{Transport: transport}}
}

func TestTrackRecoversTransientFailure(t *testing.T) {
	stock, err := os.ReadFile("testdata/in-stock.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		status     int
		retryAfter string
		err        error
		elapsed    time.Duration
	}{
		{"unavailable", 503, "", nil, 2 * time.Second},
		{"HTTP date", 503, "date", nil, 9 * time.Second},
		{"malformed header", 429, "unknown", nil, 2 * time.Second},
		{"timeout", 0, "", os.ErrDeadlineExceeded, 2 * time.Second},
		{"connection dropped", 0, "", io.ErrUnexpectedEOF, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				attempts := 0
				tr := lookupTracker([]string{"00026"}, func(r *http.Request) (*http.Response, error) {
					attempts++
					if r.FormValue("productSearch") != "00026" {
						t.Error("missing product code")
					}
					if attempts > 1 {
						return response(200, string(stock)), nil
					}
					if tc.err != nil {
						return nil, tc.err
					}
					resp := response(tc.status, "unavailable")
					header := tc.retryAfter
					if header == "date" {
						header = start.Add(tc.elapsed).UTC().Format(http.TimeFormat)
					}
					resp.Header.Set("Retry-After", header)
					return resp, nil
				})
				items, err := tr.Track()
				if err != nil || len(items) != 16 || attempts != 2 || time.Since(start) != tc.elapsed {
					t.Fatalf("attempts=%d, elapsed=%v, items=%d, err=%v", attempts, time.Since(start), len(items), err)
				}
			})
		})
	}
}

func TestSharedRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var mu sync.Mutex
		var starts []time.Duration
		codes := strings.Fields("A B C D E F G H I J K L M N")
		tr := lookupTracker(codes, func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			starts = append(starts, time.Since(start))
			n := len(starts)
			mu.Unlock()
			if n == 1 {
				// Other workers are already waiting when the first response arrives.
				time.Sleep(250 * time.Millisecond)
				resp := response(429, "slow down")
				resp.Header.Set("Retry-After", "5")
				return resp, nil
			}
			return response(200, noMatchHTML), nil
		})
		if _, err := tr.Track(); err != nil || len(starts) != len(codes)+1 {
			t.Fatalf("starts=%v, err=%v", starts, err)
		}
		if starts[1]-starts[0] < 5250*time.Millisecond {
			t.Errorf("ignored server cooldown: %v", starts)
		}
		for i := 2; i < len(starts); i++ {
			// One worker may already be waiting at the slower rate when
			// the tenth success arrives. Subsequent starts must recover.
			gap := starts[i] - starts[i-1]
			if gap < 750*time.Millisecond || (i <= 10 && gap < 1500*time.Millisecond) ||
				(i >= 12 && gap != 750*time.Millisecond) {
				t.Fatalf("unexpected gap before request %d = %v, starts=%v", i+1, gap, starts)
			}
		}
	})
}

func TestOverlappingRateLimitsExtendPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var calls atomic.Int32
		tr := lookupTracker([]string{"A", "B", "C", "D"}, func(r *http.Request) (*http.Response, error) {
			n := calls.Add(1)
			switch n {
			case 1, 2:
				resp := response(429, "slow down")
				if n == 1 {
					time.Sleep(time.Second) // second request already in flight
					resp.Header.Set("Retry-After", "8")
				} else {
					time.Sleep(time.Second)
					resp.Header.Set("Retry-After", "10")
				}
				return resp, nil
			default:
				if elapsed := time.Since(start); elapsed < 11750*time.Millisecond+time.Duration(n-3)*3*time.Second {
					t.Errorf("request %d started too soon at %v", n, elapsed)
				}
				return response(200, noMatchHTML), nil
			}
		})
		_, stats, err := tr.TrackWithStats(context.Background())
		if err != nil || calls.Load() != 6 || stats.Requests != 6 || stats.Retries != 2 || stats.RateLimited != 2 || stats.Cooldown != 10750*time.Millisecond {
			t.Fatalf("calls=%d, stats=%+v, err=%v", calls.Load(), stats, err)
		}
	})
}

func TestLookupStops(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		header string
		cancel bool
	}{
		{"permanent error", 404, "", false},
		{"malformed HTML", 200, "", false},
		{"beyond lookup deadline", 429, "120", false},
		{"overflow", 429, "9999999999999999999999", false},
		{"canceled during pause", 429, "60", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				start := time.Now()
				if tc.cancel {
					time.AfterFunc(2*time.Second, cancel)
				}
				attempts := 0
				tr := lookupTracker([]string{"00026"}, func(r *http.Request) (*http.Response, error) {
					attempts++
					resp := response(tc.status, "unavailable")
					resp.Header.Set("Retry-After", tc.header)
					return resp, nil
				})
				items, err := tr.TrackContext(ctx)
				if err == nil || items != nil || attempts != 1 || time.Since(start) > 2*time.Second {
					t.Fatalf("attempts=%d, elapsed=%v, items=%v, err=%v", attempts, time.Since(start), items, err)
				}
				if tc.header == "120" && !strings.Contains(err.Error(), "2m0s") {
					t.Fatalf("missing requested delay: %v", err)
				}
				if tc.cancel && !errors.Is(err, context.Canceled) {
					t.Fatalf("lost cancellation: %v", err)
				}
			})
		})
	}
}

func TestTrackCancelsOtherRequestsOnFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var calls atomic.Int32
		tr := lookupTracker([]string{"A", "B", "C", "D"}, func(r *http.Request) (*http.Response, error) {
			if calls.Add(1) == 3 {
				return response(403, "forbidden"), nil
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		items, err := tr.Track()
		if items != nil || err == nil || !strings.Contains(err.Error(), "403") || calls.Load() != 3 || time.Since(start) != 1500*time.Millisecond {
			t.Fatalf("calls=%d, elapsed=%v, items=%v, err=%v", calls.Load(), time.Since(start), items, err)
		}
	})
}

func TestTrackRejectsPartialRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		attempts := 0
		tr := lookupTracker([]string{"00026", "failed"}, func(r *http.Request) (*http.Response, error) {
			if err := r.ParseForm(); err != nil {
				return nil, err
			}
			if r.Form.Get("productSearch") == "failed" {
				attempts++
				return response(503, "unavailable"), nil
			}
			data, err := os.ReadFile("testdata/in-stock.html")
			if err != nil {
				return nil, err
			}
			return response(200, string(data)), nil
		})
		items, err := tr.Track()
		if err == nil || items != nil || !strings.Contains(err.Error(), "incomplete refresh: product failed:") {
			t.Fatalf("partial refresh accepted: items=%v err=%v", items, err)
		}
		// Either selected product can receive the first slot.
		if attempts != 3 || time.Since(start) < 6*time.Second || time.Since(start) > 6750*time.Millisecond {
			t.Fatalf("attempts=%d, elapsed=%v", attempts, time.Since(start))
		}
	})
}

func TestParseVerifiedResponses(t *testing.T) {
	for _, tc := range []struct {
		file, code string
		want       int
	}{
		{"in-stock.html", "00026", 16},
		{"out-of-stock.html", "19730", 0},
		{"no-match.html", "17536", 0},
	} {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			items, err := (&Tracker{}).parseSearchResults(tc.code, NCProduct{ListingType: "Listed"}, string(data))
			if err != nil || len(items) != tc.want {
				t.Fatalf("items=%d want=%d err=%v", len(items), tc.want, err)
			}
			for _, item := range items {
				if item.ProductID != tc.code || item.Quantity <= 0 || item.ListingType != "Listed" {
					t.Fatalf("unexpected item: %+v", item)
				}
			}
		})
	}
}

func TestParseRejectsUnknownOrIncompleteResponses(t *testing.T) {
	for name, body := range map[string]string{
		"maintenance":          "<html><body>Temporarily unavailable</body></html>",
		"empty container":      `<div id="productSearchResults"></div>`,
		"unscoped no match":    `<p>Sorry, your search did not return any results.</p>`,
		"missing inventory":    productHTML("00026", ""),
		"wrong product":        productHTML("99999", `<p class="out-of-stock">All Locations Out of Stock</p>`),
		"changed out of stock": productHTML("00026", `<p class="out-of-stock">Service error</p>`),
		"bad quantity":         productHTML("00026", `<div class="inventory-collapse"><ul><li><span class="address">7200 Sandy Fork Rd.</span><span class="quantity">Unavailable</span></li></ul></div>`),
		"missing address":      productHTML("00026", `<div class="inventory-collapse"><ul><li><span class="quantity">1 in stock</span></li></ul></div>`),
		"duplicate products":   productHTML("00026", `<p class="out-of-stock">All Locations Out of Stock</p><div class="wake-product"><small>PLU: 00026</small></div>`),
		"partial parse":        productHTML("00026", `<div class="inventory-collapse"><ul><li><span class="address">7200 Sandy Fork Rd.</span><span class="quantity">1 in stock</span></li><li>Unavailable</li></ul></div>`),
	} {
		t.Run(name, func(t *testing.T) {
			items, err := (&Tracker{}).parseSearchResults("00026", NCProduct{}, body)
			if err == nil || items != nil {
				t.Fatalf("unsafe response accepted: items=%v err=%v", items, err)
			}
		})
	}
}

const noMatchHTML = `<div id="productSearchResults"><p>Sorry, your search did not return any results.</p></div>`

func productHTML(code, inventory string) string {
	return fmt.Sprintf(`<div id="productSearchResults"><div class="wake-product"><h4>Fixture</h4><small>PLU: %s</small>%s</div></div>`, code, inventory)
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestStoreRows(t *testing.T) {
	const row = `<li><span class="address">7200 Sandy Fork Rd.<br/>Raleigh, NC 27609</span><span class="quantity">1,234 in stock</span></li>`
	parse := func(rows string) (int, error) {
		body := productHTML("00026", `<div class="inventory-collapse"><ul>`+rows+`</ul></div>`)
		items, err := (&Tracker{}).parseSearchResults("00026", NCProduct{}, body)
		if err != nil || len(items) == 0 {
			return 0, err
		}
		return items[0].Quantity, nil
	}
	if qty, err := parse(row); err != nil || qty != 1234 {
		t.Fatalf("quantity=%d, err=%v", qty, err)
	}
	if _, err := parse(row + row); err == nil {
		t.Fatal("duplicate store accepted")
	}
}
