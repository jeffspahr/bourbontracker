package durham

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testTracker(t *testing.T) *Tracker {
	t.Helper()
	path := filepath.Join(t.TempDir(), "products.json")
	const catalog = `[
		{"nc_code":"18366","brand_name":"Buffalo Trace","listing_type":"Allocation"},
		{"nc_code":"20195","brand_name":"Woodford Baccarat","listing_type":"Limited"},
		{"nc_code":"00026","brand_name":"Wyoming Whiskey","listing_type":"Listed"}
	]`
	if err := os.WriteFile(path, []byte(catalog), 0600); err != nil {
		t.Fatal(err)
	}
	tr, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestLookupSelection(t *testing.T) {
	tr := testTracker(t)
	if tr.StoreCount() != 10 || tr.ListingType("18366") != "Allocation" ||
		!slices.Equal(tr.ProductCodes(), []string{"00026", "18366", "20195"}) {
		t.Fatal("unexpected tracker metadata")
	}
	var calls []string
	tr.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "www.durhamabc.com" || r.URL.RawQuery != "" {
			t.Fatalf("unexpected request: %v", r)
		}
		calls = append(calls, r.URL.Path)
		body := inStock
		if r.URL.Path == "/products/00026" {
			body = strings.Replace(outOfStock, "20195", "00026", 1)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	tr.SetProductsToTrack([]string{"18366", "00026", "18366"})
	items, err := tr.Track()
	if err != nil || len(items) != 3 || !slices.Equal(calls, []string{"/products/00026", "/products/18366"}) {
		t.Fatalf("unexpected results: %v, %v, calls %v", items, err, calls)
	}
	tr.SetProductsToTrack(nil)
	if got, err := tr.Track(); err != nil || len(got) != 0 || len(calls) != 2 {
		t.Fatal("empty selection should perform no lookups")
	}
	tr.SetProductsToTrack([]string{"18366", "99999"})
	if _, err := tr.Track(); err == nil || len(calls) != 2 {
		t.Fatal("unknown product should fail before any lookup")
	}
}

func TestFailureDiscardsPartialRefresh(t *testing.T) {
	tr := testTracker(t)
	tr.SetProductsToTrack([]string{"18366", "20195"})
	calls := 0
	tr.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		status := http.StatusOK
		if calls > 1 {
			status = http.StatusTooManyRequests
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(inStock))}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tr.TrackContext(ctx); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatal("canceled scan made requests")
	}
	if items, err := tr.Track(); err == nil || !strings.Contains(err.Error(), "429") || items != nil || calls != 2 {
		t.Fatalf("expected immediate stop with no partial rows, got %v, %v, %d calls", items, err, calls)
	}
}
