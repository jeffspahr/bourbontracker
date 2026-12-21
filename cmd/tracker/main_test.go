package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/nc/wake"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

func TestLoadExistingInventoryUsesActiveFilename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory-nc.json")
	want := []tracker.InventoryItem{{ProductID: "A", State: "NC", County: "Wake", Quantity: 7}}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".previous", data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := loadExistingInventory(path); len(got) != 0 {
		t.Fatalf("unexpected cache source: %v", got)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := loadExistingInventory(path); !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
}

func TestProductFreshnessSelection(t *testing.T) {
	for _, tc := range []struct {
		name, catalog, cached string
		age                   time.Duration
		update                bool
	}{
		{"fresh listed", "Listed", "Listed", 2 * time.Hour, false},
		{"old listed", "Listed", "Listed", 25 * time.Hour, true},
		{"fresh allocation", "Allocation", "Allocation", 30 * time.Minute, false},
		{"old allocation", "Allocation", "Allocation", 2 * time.Hour, true},
		{"newly allocated", "Allocation", "Listed", time.Minute, true},
		{"newly listed", "Listed", "Allocation", time.Minute, true},
		{"absent", "Listed", "", 0, true},
		{"future timestamp", "Listed", "Listed", -time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "products.json")
			writeFile(t, path, `[{"nc_code":"00026","brand_name":"Fixture","listing_type":"`+tc.catalog+`"}]`)
			tr, err := wake.New(path)
			if err != nil {
				t.Fatal(err)
			}
			var existing []tracker.InventoryItem
			if tc.cached != "" {
				existing = []tracker.InventoryItem{{ProductID: "00026", State: "NC", County: "Wake", ListingType: tc.cached, Timestamp: time.Now().Add(-tc.age)}}
			}
			if got, _ := selectWakeProducts(tr, existing, nil, time.Now()); (len(got) > 0) != tc.update {
				t.Fatalf("selection=%v expected update=%v", got, tc.update)
			}
		})
	}
}

func TestMixedWakeListingsRefreshEntireProduct(t *testing.T) {
	path := filepath.Join(t.TempDir(), "products.json")
	writeFile(t, path, `[{"nc_code":"00026","brand_name":"Fixture","listing_type":"Listed"}]`)
	tr, err := wake.New(path)
	if err != nil {
		t.Fatal(err)
	}
	items := []tracker.InventoryItem{
		{ProductID: "00026", State: "NC", County: "Wake", StoreID: "A", ListingType: "Allocation", Timestamp: time.Now()},
		{ProductID: "00026", State: "NC", County: "Wake", StoreID: "B", ListingType: "Listed", Timestamp: time.Now()},
	}
	if got, _ := selectWakeProducts(tr, items, nil, time.Now()); !reflect.DeepEqual(got, []string{"00026"}) {
		t.Fatalf("kept stale listings for one store: %v", got)
	}
}

func TestMergeInventoryUsesSuccessfulSelectionIncludingZeroStock(t *testing.T) {
	old := []tracker.InventoryItem{
		{ProductID: "A", State: "NC", County: "Wake", Quantity: 7},
		{ProductID: "B", State: "NC", County: "Wake", Quantity: 4},
		{ProductID: "C", State: "NC", County: "Wake", Quantity: 9},
		{ProductID: "A", State: "VA", Quantity: 3},
		{ProductID: "A", State: "NC", County: "Other", Quantity: 5},
	}
	newItems := []tracker.InventoryItem{{ProductID: "A", State: "NC", County: "Wake", Quantity: 2}}
	want := []tracker.InventoryItem{old[2], old[3], old[4], newItems[0]}
	if got := mergeInventory(old, newItems, []string{"A", "B"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
	if got := mergeInventory(old, nil, nil); !reflect.DeepEqual(got, old) {
		t.Fatalf("empty selection changed cache: %v", got)
	}
	if got := mergeInventory(old[:1], nil, []string{"A"}); got == nil || len(got) != 0 {
		t.Fatalf("zero stock must clear old row: %v", got)
	}
}

func TestMergeInventoryDoesNotAliasInputs(t *testing.T) {
	existing := []tracker.InventoryItem{{ProductID: "A", State: "NC", County: "Wake", Quantity: 7}}
	incoming := []tracker.InventoryItem{{ProductID: "B", State: "NC", County: "Wake", Quantity: 2}}

	merged := mergeInventory(existing, incoming, []string{"B"})
	if len(merged) != 2 {
		t.Fatalf("merged inventory has %d items, want 2", len(merged))
	}
	merged[0].Quantity = 99
	merged[1].Quantity = 98
	if existing[0].Quantity != 7 || incoming[0].Quantity != 2 {
		t.Fatalf("merged inventory aliases its inputs: existing=%v incoming=%v", existing, incoming)
	}

	if empty := mergeInventory(nil, nil, nil); empty == nil || len(empty) != 0 {
		t.Fatalf("empty merge must return an empty array, got %v", empty)
	}
}

func TestWriteEmptyInventoryAsArray(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory.json")
	if err := writeInventory(inventoryOutput{path: path}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[]" {
		t.Fatalf("empty inventory=%s", data)
	}
}

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWakeRefreshCLI(t *testing.T) {
	if mode := os.Getenv("TRACKER_TEST_FAILURE_MODE"); mode != "" {
		*enableVA, *enableWake = false, true
		*outputNCFile = os.Getenv("TRACKER_TEST_CACHE")
		*ncProductsFile = os.Getenv("TRACKER_TEST_PRODUCTS")
		http.DefaultTransport = stubTransport(func(r *http.Request) (*http.Response, error) {
			status := 503
			if mode == "unknown-html" || mode == "recent-empty" {
				status = 200
			}
			body := "<html>Maintenance</html>"
			if mode == "zero-stock" {
				status = 200
				body = `<div id="productSearchResults"><p>Sorry, your search did not return any results.</p></div>`
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		os.Args = []string{"tracker"}
		main()
		return
	}
	for _, mode := range []string{"http-error", "unknown-html", "zero-stock", "fresh-cache", "recent-empty"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			cache, products := filepath.Join(dir, "inventory-nc.json"), filepath.Join(dir, "products.json")
			original := `[{"bt.productId":"00026","bt.state":"NC","bt.county":"Wake","bt.listingType":"Listed","bt.quantity":7,"@timestamp":"2020-01-01T00:00:00Z"}]`
			if mode == "fresh-cache" {
				original = strings.Replace(original, "2020-01-01T00:00:00Z", time.Now().UTC().Format(time.RFC3339), 1)
			}
			empty := `{"00026":"` + time.Now().UTC().Add(-6*time.Hour).Format(time.RFC3339) + `"}`
			if mode == "recent-empty" {
				original = "[]"
			}
			if mode != "zero-stock" {
				writeFile(t, cache+".empty", empty)
			}
			writeFile(t, cache, original)
			writeFile(t, products, `[{"nc_code":"00026","brand_name":"Fixture","listing_type":"Listed"}]`)
			summary := filepath.Join(dir, "summary.md")
			t.Setenv("GITHUB_STEP_SUMMARY", summary)
			cmd := exec.Command(os.Args[0], "-test.run=^TestWakeRefreshCLI$")
			cmd.Env = append(os.Environ(), "TRACKER_TEST_FAILURE_MODE="+mode, "TRACKER_TEST_CACHE="+cache, "TRACKER_TEST_PRODUCTS="+products)
			output, err := cmd.CombinedOutput()
			failed := mode == "http-error" || mode == "unknown-html"
			if failed && (err == nil || !strings.Contains(string(output), "cached inventory unchanged")) {
				t.Fatalf("expected failed CLI refresh: err=%v output=%s", err, output)
			} else if !failed && err != nil {
				t.Fatalf("expected successful CLI refresh: err=%v output=%s", err, output)
			}
			report, readErr := os.ReadFile(summary)
			if readErr != nil || !strings.Contains(string(report), "NC Wake County ABC") {
				t.Fatalf("missing Wake summary: %s err=%v", report, readErr)
			}
			if mode == "http-error" && !strings.Contains(string(report), "| NC Wake County ABC | 3 | 2 | 0 | 3 |") {
				t.Fatalf("missing counts for failed refresh: %s", report)
			}
			if mode == "recent-empty" && !strings.Contains(string(report), "| NC Wake County ABC | 0 | 0 |") {
				t.Fatalf("incorrect counts for cached scan: %s", report)
			}
			data, err := os.ReadFile(cache)
			if err != nil {
				t.Fatal(err)
			}
			if failed && string(data) != original {
				t.Fatalf("cache overwritten on failure: %s err=%v", data, err)
			}
			if mode == "zero-stock" && string(data) != "[]" {
				t.Fatalf("successful zero stock retained cached rows: %s", data)
			}
			metadata, err := os.ReadFile(cache + ".empty")
			if err != nil {
				t.Fatal(err)
			}
			if (failed || mode == "recent-empty") && string(metadata) != empty {
				t.Fatalf("renewed or overwrote previous empty result: %s", metadata)
			}
			if mode == "recent-empty" && (string(data) != "[]" || !strings.Contains(string(output), "No products need updating")) {
				t.Fatalf("recent empty triggered another request: %s", output)
			}
			if mode == "zero-stock" {
				var saved map[string]time.Time
				if err := json.Unmarshal(metadata, &saved); err != nil || len(saved) != 1 || time.Since(saved["00026"]) > time.Minute {
					t.Fatalf("did not cache confirmed zero: %s (%v)", metadata, err)
				}
			}
			if mode == "fresh-cache" {
				if string(metadata) != "{}" {
					t.Fatalf("kept a conflicting empty result: %s", metadata)
				}
				var before, after []tracker.InventoryItem
				if err := json.Unmarshal([]byte(original), &before); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(data, &after); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(before, after) || !strings.Contains(string(output), "No products need updating") {
					t.Fatalf("fresh cache not preserved: data=%s output=%s", data, output)
				}
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestNonexistentVAStoreDoesNotBlockWakeCLI(t *testing.T) {
	if dir := os.Getenv("TRACKER_TEST_MISSING_VA_STORE"); dir != "" {
		*enableVA, *enableWake = true, true
		*storesFile, *productsFile = filepath.Join(dir, "stores"), filepath.Join(dir, "products.json")
		*ncProductsFile = filepath.Join(dir, "nc-products.json")
		*outputVAFile, *outputNCFile = filepath.Join(dir, "inventory-va.json"), filepath.Join(dir, "inventory-nc.json")
		http.DefaultTransport = stubTransport(func(r *http.Request) (*http.Response, error) {
			status, body := 200, `<div id="productSearchResults"><p>Sorry, your search did not return any results.</p></div>`
			if r.URL.Host == "www.abc.virginia.gov" {
				if r.URL.Query().Get("storeNumbers") == "78" {
					status, body = 400, "No Store exists for store number &#39;078&#39;"
				} else {
					body = `{"products":[{"productId":"P","storeInfo":{"quantity":7,"storeId":32}}]}`
				}
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		os.Args = []string{"tracker"}
		main()
		return
	}

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "stores"), "78\n32\n")
	writeFile(t, filepath.Join(dir, "products.json"), `{"P":"Fixture"}`)
	writeFile(t, filepath.Join(dir, "nc-products.json"), `[{"nc_code":"00026","brand_name":"Fixture","listing_type":"Listed"}]`)
	writeFile(t, filepath.Join(dir, "inventory-va.json"), `[{"bt.productId":"P","bt.state":"VA","bt.storeId":"78","bt.quantity":5}]`)
	writeFile(t, filepath.Join(dir, "inventory-nc.json"), `[{"bt.productId":"00026","bt.state":"NC","bt.county":"Wake","bt.quantity":7,"@timestamp":"2020-01-01T00:00:00Z"}]`)
	summary := filepath.Join(dir, "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	cmd := exec.Command(os.Args[0], "-test.run=^TestNonexistentVAStoreDoesNotBlockWakeCLI$")
	cmd.Env = append(os.Environ(), "TRACKER_TEST_MISSING_VA_STORE="+dir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("refresh failed: err=%v output=%s", err, output)
	}
	report, err := os.ReadFile(summary)
	if err != nil || strings.Count(string(report), "| Region |") != 1 || !strings.Contains(string(report), "| NC Wake County ABC | 1 | 0 |") ||
		!strings.Contains(string(report), "| VA ABC | 2 | 0 |") || strings.Contains(string(report), "Fixture") {
		t.Fatalf("expected aggregate totals for both regions: %s err=%v", report, err)
	}
	vaData, err := os.ReadFile(filepath.Join(dir, "inventory-va.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vaItems []tracker.InventoryItem
	if err := json.Unmarshal(vaData, &vaItems); err != nil {
		t.Fatal(err)
	}
	if len(vaItems) != 1 || vaItems[0].StoreID != "32" || vaItems[0].Quantity != 7 {
		t.Fatalf("VA snapshot retained a missing store or lost active inventory: %s", vaData)
	}
	ncData, err := os.ReadFile(filepath.Join(dir, "inventory-nc.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(ncData) != "[]" {
		t.Fatalf("Wake refresh did not run and clear zero stock: %s output=%s", ncData, output)
	}
}

func TestCurrentWakeInventoryDropsRetiredProducts(t *testing.T) {
	cache := []tracker.InventoryItem{
		{ProductID: "active", State: "NC", County: "Wake"},
		{ProductID: "retired", State: "NC", County: "Wake"},
		{ProductID: "active", State: "VA"},
	}
	if got := currentWakeInventory(cache, []string{"active"}); len(got) != 1 || got[0].ProductID != "active" || got[0].State != "NC" {
		t.Fatalf("unexpected cache contents: %+v", got)
	}
}

func TestEmptyWakeSelection(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), "products.json")
	writeFile(t, path, `[
		{"nc_code":"00001","listing_type":"Listed"},
		{"nc_code":"00002","listing_type":"Listed"},
		{"nc_code":"00003","listing_type":"Listed"},
		{"nc_code":"00004","listing_type":"Listed"},
		{"nc_code":"00005","listing_type":"Listed"},
		{"nc_code":"00006","listing_type":"Allocation"},
		{"nc_code":"00007","listing_type":"Limited"},
		{"nc_code":"00008","listing_type":"Barrel"},
		{"nc_code":"00009","listing_type":"Christmas"},
		{"nc_code":"00010","listing_type":"Listed"}
	]`)
	tr, err := wake.New(path)
	if err != nil {
		t.Fatal(err)
	}
	empty := map[string]time.Time{"retired": now}
	for _, code := range tr.ProductCodes() {
		empty[code] = now
	}
	empty["00001"] = now.Add(-6 * time.Hour)
	empty["00002"] = now.Add(-8 * time.Hour)
	empty["00003"] = now.Add(time.Second)
	delete(empty, "00010") // brand new code
	items := []tracker.InventoryItem{
		{State: "NC", County: "Wake", ProductID: "00004", ListingType: "Listed", Timestamp: now.Add(-25 * time.Hour)},
		{State: "NC", County: "Wake", ProductID: "00005", ListingType: "Limited", Timestamp: now},
	}
	updates, reused := selectWakeProducts(tr, items, empty, now)
	slices.Sort(updates)
	if !slices.Equal(updates, []string{"00002", "00003", "00004", "00005", "00006", "00007", "00008", "00009", "00010"}) ||
		!reflect.DeepEqual(reused, map[string]time.Time{"00001": empty["00001"]}) {
		t.Fatalf("updates=%v reused=%v", updates, reused)
	}
	updates, reused = selectWakeProducts(tr, nil, reused, now.Add(2*time.Hour))
	if len(updates) != 10 || len(reused) != 0 {
		t.Fatalf("extended freshness: updates=%v reused=%v", updates, reused)
	}
}

func TestInvalidEmptyCacheIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory-nc.json.empty")
	for _, raw := range []string{`null`, `[]`, `{`, `{"00026":"2026-12-21T00:00:00Z","00027":"unknown"}`} {
		writeFile(t, path, raw)
		if got := loadEmptyListed(path); len(got) != 0 {
			t.Fatalf("reused corrupt cache %s: %v", raw, got)
		}
	}
}

func TestRequestSummaryIncludesElapsedCooldown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", path)
	reportRequests("VA ABC", tracker.RequestStats{
		Requests: 381, Retries: 1, RateLimited: 1, Cooldown: 30 * time.Second,
	}, 150*time.Second)
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "| VA ABC | 381 | 1 | 1 | 0 | 30s | 2m30s |") {
		t.Fatalf("incorrect summary: %s err=%v", data, err)
	}
}
