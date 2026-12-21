package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffspahr/bourbontracker/pkg/alerts"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

func TestRegionalBaseline(t *testing.T) {
	baseline := filepath.Join(t.TempDir(), "previous.json")
	current := "../../test/new-inventory-nc.json"
	for _, tc := range []struct {
		data  string
		valid bool
	}{
		{"", false}, {"null", false}, {"bad", false}, {"[{}]", false}, {"[]", true},
	} {
		if tc.data != "" {
			if err := os.WriteFile(baseline, []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		_, items := regionPair("NC", baseline, current)
		if (len(items) > 0) != tc.valid {
			t.Fatalf("wrong comparison for previous=%q, got %d items", tc.data, len(items))
		}
	}
	if _, items := regionPair("VA", baseline, current); len(items) != 0 {
		t.Error("accepted NC data for VA")
	}
}

func TestCatalogExpansionAlerts(t *testing.T) {
	seed := filepath.Join(t.TempDir(), "seed.json")
	if err := os.WriteFile(seed, []byte(`[{"nc_code":"00001"},{"nc_code":"00002"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	item := func(state, code, store string, quantity int) tracker.InventoryItem {
		return tracker.InventoryItem{State: state, ProductID: code, StoreID: store, Quantity: quantity}
	}
	old := []tracker.InventoryItem{item("NC", "00001", "A", 1), item("NC", "00003", "A", 1)}
	current := []tracker.InventoryItem{
		item("NC", "00001", "A", 2), // quantity increase
		item("NC", "00001", "B", 1), // new store
		item("NC", "00002", "A", 1), // previously sold out
		item("NC", "00003", "A", 1), // outside seed, previously in stock
		item("NC", "00003", "B", 1),
		item("NC", "00004", "A", 4), // first scan of both stores
		item("NC", "00004", "B", 7),
	}
	va := item("VA", "00004", "A", 1)
	changes := alerts.DetectChanges(old, append([]tracker.InventoryItem{va}, current...))
	if err := baselineNewNCProducts(changes, old, seed); err != nil {
		t.Fatal(err)
	}
	if len(changes.QuantityChanges) != 1 || len(changes.NewItems) != 4 {
		t.Fatalf("unexpected changes: %+v", changes)
	}
	for _, arrival := range changes.NewItems {
		if arrival.State == "NC" && arrival.ProductID == "00004" {
			t.Errorf("initial expansion triggered an arrival: %+v", arrival)
		}
	}
	// The unfiltered current inventory is the baseline for subsequent runs.
	next := append([]tracker.InventoryItem{}, current...)
	next[5].Quantity++
	next = append(next, item("NC", "00004", "C", 2), item("NC", "00005", "A", 1))
	changes = alerts.DetectChanges(current, next)
	if err := baselineNewNCProducts(changes, current, ""); err != nil {
		t.Fatal(err)
	}
	if len(changes.QuantityChanges) != 1 || len(changes.NewItems) != 2 {
		t.Fatalf("subsequent arrivals or increases lost: %+v", changes)
	}
	changes.NewItems = append(changes.NewItems, va)
	if err := baselineNewNCProducts(changes, current, seed+".missing"); err == nil {
		t.Fatal("missing catalog silently allowed alerts")
	}
	if len(changes.NewItems) != 1 || changes.NewItems[0].State != "VA" || len(changes.QuantityChanges) != 1 {
		t.Fatalf("catalog error should skip only NC arrivals: %+v", changes)
	}
}
