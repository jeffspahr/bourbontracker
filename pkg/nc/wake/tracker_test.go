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
	"testing"
	"testing/synctest"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/boardhttp"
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
			calls := map[string]int{}
			tr := lookupTracker([]string{"A", "B"}, func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil {
					return nil, err
				}
				code := r.Form.Get("productSearch")
				calls[code]++
				return response(200, noMatchHTML), nil
			})
			if tc.set {
				tr.SetProductsToTrack(tc.codes)
			}
			items, err := tr.Track()
			if err != nil || len(items) != 0 {
				t.Fatalf("items=%v err=%v", items, err)
			}
			if !reflect.DeepEqual(calls, tc.want) {
				t.Fatalf("calls=%v want=%v", calls, tc.want)
			}
		})
	}
}

func TestTrackRejectsUnknownSelection(t *testing.T) {
	tr := lookupTracker([]string{"A"}, nil)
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
	return newTracker(products, &http.Client{Transport: transport})
}

func TestTrackRecoversTransientFailure(t *testing.T) {
	stock, err := os.ReadFile("testdata/in-stock.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status int
		err    error
	}{
		{"unavailable", 503, nil},
		{"timeout", 0, os.ErrDeadlineExceeded},
		{"connection dropped", 0, io.ErrUnexpectedEOF},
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
					return response(tc.status, "unavailable"), nil
				})
				items, err := tr.Track()
				if err != nil || len(items) != 16 || attempts != 2 || time.Since(start) != 2*time.Second {
					t.Fatalf("attempts=%d, elapsed=%v, items=%d, err=%v", attempts, time.Since(start), len(items), err)
				}
			})
		})
	}
}

func TestStopAtHostRestriction(t *testing.T) {
	for _, status := range []int{403, 429, 503} {
		calls := 0
		restriction := &boardhttp.Cooldown{Host: "wakeabc.com", Status: status}
		tr := lookupTracker([]string{"A", "B"}, func(r *http.Request) (*http.Response, error) {
			calls++
			return nil, restriction
		})
		if items, err := tr.Track(); items != nil || !errors.Is(err, restriction) || calls != 1 {
			t.Fatalf("calls=%d items=%v err=%v", calls, items, err)
		}
	}
}

func TestLookupStops(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		cancel bool
	}{
		{"permanent error", 404, false},
		{"malformed HTML", 200, false},
		{"rate limited", 429, false},
		{"canceled during pause", 503, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				start := time.Now()
				if tc.cancel {
					time.AfterFunc(time.Second, cancel)
				}
				attempts := 0
				tr := lookupTracker([]string{"00026"}, func(r *http.Request) (*http.Response, error) {
					attempts++
					return response(tc.status, "unavailable"), nil
				})
				items, err := tr.TrackContext(ctx)
				if err == nil || items != nil || attempts != 1 || time.Since(start) > 2*time.Second {
					t.Fatalf("attempts=%d, elapsed=%v, items=%v, err=%v", attempts, time.Since(start), items, err)
				}
				if tc.cancel && !errors.Is(err, context.Canceled) {
					t.Fatalf("lost cancellation: %v", err)
				}
			})
		})
	}
}

func TestCancellationDuringLastLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	tr := lookupTracker([]string{"00026"}, func(r *http.Request) (*http.Response, error) {
		cancel()
		return response(200, noMatchHTML), nil
	})
	if items, err := tr.TrackContext(ctx); items != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("items=%v, err=%v", items, err)
	}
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
		if err == nil || items != nil || !strings.Contains(err.Error(), "product failed:") {
			t.Fatalf("partial refresh accepted: items=%v err=%v", items, err)
		}
		if attempts != 3 || time.Since(start) != 6*time.Second {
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
				if item.ProductID != tc.code || item.PriceCents != 3995 || item.Quantity <= 0 || item.ListingType != "Listed" {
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

func TestOptionalWakePrice(t *testing.T) {
	data, err := os.ReadFile("testdata/in-stock.html")
	if err != nil {
		t.Fatal(err)
	}
	const original = `<span class="price">39.95 USD</span>`
	for _, replacement := range []string{"", original + original, `<span class="price">TBD</span>`} {
		body := strings.Replace(string(data), original, replacement, 1)
		items, err := (&Tracker{}).parseSearchResults("00026", NCProduct{}, body)
		if err != nil || len(items) != 16 || items[0].PriceCents != 0 {
			t.Fatalf("expected unpriced stock for %q, got %d stores, err=%v", replacement, len(items), err)
		}
	}
}

func TestWendellDirectionsKeepReportedID(t *testing.T) {
	body := productHTML("00026", `<div class="inventory-collapse"><ul><li><span class="address">1455 Upward Drive<br/>Wendell, NC 27571</span><span class="quantity">1 in stock</span></li></ul></div>`)
	rows, err := (&Tracker{}).parseSearchResults("00026", NCProduct{}, body)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	got := rows[0]
	if got.StoreID != "1455 Upward Drive Wendell, NC 27571" || got.StoreAddress != "1455 Upward Drive, Wendell, NC 27591" || got.Location.Latitude != 35.80440179 || got.Location.Longitude != -78.41944585 {
		t.Fatal(got)
	}
}
