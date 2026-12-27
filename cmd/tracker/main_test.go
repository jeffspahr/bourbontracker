package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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
	if got, err := loadExistingInventory(path); err != nil || len(got) != 0 {
		t.Fatalf("unexpected cache source: %v", got)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := loadExistingInventory(path); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
}

func TestCacheFailuresBlockColdScan(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadExistingInventory(dir); err == nil {
		t.Fatal("accepted unreadable cache")
	}
	for _, data := range []string{"", "null", "[", "[{}]", `[{"bt.state":"VA"}]`} {
		path := filepath.Join(dir, "cache.json")
		writeFile(t, path, data)
		if _, err := loadExistingInventory(path); err == nil {
			t.Fatalf("accepted invalid cache %q", data)
		}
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
			if got := (ncBoard{name: "Wake", source: tr, codes: tr.ProductCodes()}).productsNeedingUpdate(existing, nil); (len(got) > 0) != tc.update {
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
	if got := (ncBoard{name: "Wake", source: tr, codes: tr.ProductCodes()}).productsNeedingUpdate(items, nil); !reflect.DeepEqual(got, []string{"00026"}) {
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
	if got := mergeInventory("Wake", old, newItems, []string{"A", "B"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
	if got := mergeInventory("Wake", old, nil, nil); !reflect.DeepEqual(got, old) {
		t.Fatalf("empty selection changed cache: %v", got)
	}
	if got := mergeInventory("Wake", old[:1], nil, []string{"A"}); got == nil || len(got) != 0 {
		t.Fatalf("zero stock must clear old row: %v", got)
	}
}

func TestMergeInventoryDoesNotAliasInputs(t *testing.T) {
	existing := []tracker.InventoryItem{{ProductID: "A", State: "NC", County: "Wake", Quantity: 7}}
	incoming := []tracker.InventoryItem{{ProductID: "B", State: "NC", County: "Wake", Quantity: 2}}

	merged := mergeInventory("Wake", existing, incoming, []string{"B"})
	if len(merged) != 2 {
		t.Fatalf("merged inventory has %d items, want 2", len(merged))
	}
	merged[0].Quantity = 99
	merged[1].Quantity = 98
	if existing[0].Quantity != 7 || incoming[0].Quantity != 2 {
		t.Fatalf("merged inventory aliases its inputs: existing=%v incoming=%v", existing, incoming)
	}

	if empty := mergeInventory("Wake", nil, nil, nil); empty == nil || len(empty) != 0 {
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
			if r.URL.Path == "/robots.txt" {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("User-agent: *\nDisallow:\n"))}, nil
			}
			status := 503
			if mode == "unknown-html" {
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
	for _, mode := range []string{"http-error", "unknown-html", "zero-stock", "fresh-cache"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			cache, products := filepath.Join(dir, "inventory-nc.json"), filepath.Join(dir, "products.json")
			original := `[{"bt.productId":"00026","bt.state":"NC","bt.county":"Wake","bt.listingType":"Listed","bt.quantity":7,"@timestamp":"2020-01-01T00:00:00Z"}]`
			if mode == "fresh-cache" {
				original = strings.Replace(original, "2020-01-01T00:00:00Z", time.Now().UTC().Format(time.RFC3339), 1)
			}
			writeFile(t, cache, original)
			writeFile(t, products, `[{"nc_code":"00026","brand_name":"Fixture","listing_type":"Listed"}]`)
			cmd := exec.Command(os.Args[0], "-test.run=^TestWakeRefreshCLI$")
			cmd.Env = append(os.Environ(), "TRACKER_TEST_FAILURE_MODE="+mode, "TRACKER_TEST_CACHE="+cache, "TRACKER_TEST_PRODUCTS="+products)
			output, err := cmd.CombinedOutput()
			failed := mode == "http-error" || mode == "unknown-html"
			if failed && (err == nil || !strings.Contains(string(output), "cached inventory unchanged")) {
				t.Fatalf("expected failed CLI refresh: err=%v output=%s", err, output)
			} else if !failed && err != nil {
				t.Fatalf("expected successful CLI refresh: err=%v output=%s", err, output)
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
			if mode == "fresh-cache" {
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
			if r.URL.Path == "/robots.txt" {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("User-agent: *\nDisallow:\n"))}, nil
			}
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
	cmd := exec.Command(os.Args[0], "-test.run=^TestNonexistentVAStoreDoesNotBlockWakeCLI$")
	cmd.Env = append(os.Environ(), "TRACKER_TEST_MISSING_VA_STORE="+dir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("refresh failed: err=%v output=%s", err, output)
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
	if got := currentBoardInventory("Wake", cache, []string{"active"}); len(got) != 1 || got[0].ProductID != "active" || got[0].State != "NC" {
		t.Fatalf("unexpected cache contents: %+v", got)
	}
}

func TestWakeHistory(t *testing.T) {
	start := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)
	row := tracker.InventoryItem{State: "NC", County: "Wake", ProductID: "20595", StoreID: "Cary", ListingType: "Allocation", Quantity: 3, Timestamp: start}
	refresh := func(old, next tracker.InventoryItem) tracker.InventoryItem {
		t.Helper()
		got := mergeInventory("Wake", []tracker.InventoryItem{old}, []tracker.InventoryItem{next}, []string{old.ProductID})
		return got[len(got)-1]
	}
	next := row
	for i := 1; i <= 4; i++ {
		next.Timestamp = start.Add(time.Duration(i) * 12 * time.Hour)
		row = refresh(row, next)
		if row.UnchangedSince != start.Unix() || row.PreviousQuantity != 0 {
			t.Fatal(row)
		}
	}
	if cached := mergeInventory("Wake", []tracker.InventoryItem{row}, nil, nil)[0]; cached != row {
		t.Fatal(cached)
	}
	next.Timestamp = row.Timestamp.Add(6 * time.Hour)
	next.Quantity = 1
	changed := refresh(row, next)
	if changed.PreviousQuantity != 3 || changed.UnchangedSince != 0 {
		t.Fatal(changed)
	}
	next.Timestamp = changed.Timestamp.Add(6 * time.Hour)
	if got := refresh(changed, next); got.UnchangedSince != changed.Timestamp.Unix() || got.PreviousQuantity != 0 {
		t.Fatal(got)
	}
	for _, mutate := range []func(*tracker.InventoryItem){
		func(i *tracker.InventoryItem) { i.StoreID = "Apex" },
		func(i *tracker.InventoryItem) { i.ProductID = "99999" },
		func(i *tracker.InventoryItem) { i.ListingType = "Listed" },
		func(i *tracker.InventoryItem) { i.Timestamp = row.Timestamp.Add(25 * time.Hour) },
		func(i *tracker.InventoryItem) { i.Timestamp = row.Timestamp.Add(-time.Hour) },
	} {
		other := next
		mutate(&other)
		if got := refresh(row, other); got != other {
			t.Fatal(got)
		}
	}
	row.ListingType = "Listed"
	next = row
	next.UnchangedSince = 0
	next.Timestamp = row.Timestamp.Add(30 * time.Hour)
	if got := refresh(row, next); got.UnchangedSince != start.Unix() {
		t.Fatal(got)
	}
}

func TestRestrictionsAcrossCLIRuns(t *testing.T) {
	if dir := os.Getenv("TEST_RESTRICTIONS_DIR"); dir != "" {
		mode := os.Getenv("TEST_RESTRICTIONS_MODE")
		*enableVA, *enableWake = true, mode == "blocked-wake"
		*storesFile, *productsFile = filepath.Join(dir, "stores"), filepath.Join(dir, "products.json")
		*ncProductsFile = filepath.Join(dir, "nc-products.json")
		*outputVAFile, *outputNCFile = filepath.Join(dir, "inventory-va.json"), filepath.Join(dir, "inventory-nc.json")
		if os.Getenv("TEST_NO_REQUESTS") != "" {
			*outputVAFile = filepath.Join(dir, "pilot-va.json")
			*outputNCFile = filepath.Join(dir, "pilot-nc.json")
		}
		http.DefaultTransport = stubTransport(func(r *http.Request) (*http.Response, error) {
			if os.Getenv("TEST_NO_REQUESTS") != "" || mode == "blocked-wake" {
				panic("unexpected request during a saved restriction")
			}
			if r.URL.Hostname() != "www.abc.virginia.gov" || !strings.HasPrefix(r.UserAgent(), "CaskWatch/") {
				panic("unexpected host or unidentified agent")
			}
			status := http.StatusForbidden
			if mode == "throttled" {
				status = http.StatusTooManyRequests
				if r.URL.Path == "/robots.txt" {
					return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
				}
			} else if r.URL.Path != "/robots.txt" {
				panic("continued after a denial")
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"86400"}}, Body: io.NopCloser(strings.NewReader("stop"))}, nil
		})
		os.Args = []string{"tracker"}
		main()
		return
	}
	for _, mode := range []string{"denied", "throttled", "blocked-wake"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "stores"), "32\n33\n")
			writeFile(t, filepath.Join(dir, "products.json"), `{"P":"Fixture"}`)
			writeFile(t, filepath.Join(dir, "nc-products.json"), `[{"nc_code":"00026","brand_name":"Fixture","listing_type":"Listed"}]`)
			path := filepath.Join(dir, "inventory-va.json")
			writeFile(t, path, "[]")
			status := "403"
			if mode == "throttled" {
				status = "429"
			}
			if mode == "blocked-wake" {
				writeFile(t, filepath.Join(dir, "inventory-checks.state"), `{"Wake":{"stop":{"host":"wakeabc.com","status":403}}}`)
			}
			for i := range 2 {
				cmd := exec.Command(os.Args[0], "-test.run=^TestRestrictionsAcrossCLIRuns$")
				cmd.Env = append(os.Environ(), "TEST_RESTRICTIONS_DIR="+dir, "TEST_RESTRICTIONS_MODE="+mode)
				if i > 0 {
					cmd.Env = append(cmd.Env, "TEST_NO_REQUESTS=1")
				}
				output, err := cmd.CombinedOutput()
				if err == nil || !strings.Contains(string(output), "HTTP "+status) || strings.Contains(string(output), "panic") {
					t.Fatalf("run %d: %v %s", i, err, output)
				}
				if (mode == "denied" && !strings.Contains(string(output), "/robots.txt returned HTTP 403")) ||
					(mode == "throttled" && !strings.Contains(string(output), "data request returned HTTP 429")) {
					t.Fatalf("lost request stage on run %d: %s", i, output)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "[]" {
					t.Fatal("overwrote previous inventory", err)
				}
			}
			if mode != "blocked-wake" {
				state, err := tracker.ReadCheckState(filepath.Join(dir, "inventory-checks.state"))
				if err != nil || !state["Virginia"].Stop.Active() {
					t.Fatal("missing restriction", err)
				}
				until := state["Virginia"].Stop.Until
				if (mode == "denied" && !until.IsZero()) || (mode == "throttled" && time.Until(until) < 23*time.Hour) {
					t.Fatalf("wrong restriction for %s: %v", mode, until)
				}
			}
		})
	}
}
