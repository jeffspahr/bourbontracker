package nc

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

func TestWatchValidatesBeforeLookup(t *testing.T) {
	products := map[string]Product{}
	for n := range MaxWatch + 1 {
		code := fmt.Sprintf("%05d", n)
		products[code] = Product{NCCode: code}
	}
	calls := 0
	lookup := func(ctx context.Context, p Product) ([]tracker.InventoryItem, error) {
		calls++
		return []tracker.InventoryItem{{ProductID: p.NCCode}}, nil
	}
	w := NewWatch("Pilot", products, 1, MaxWatch, lookup)
	if _, err := w.Track(); err == nil || calls != 0 {
		t.Fatal("ran an unbounded pilot")
	}
	w.SetProductsToTrack([]string{"00001", "99999"})
	if _, err := w.Track(); err == nil || calls != 0 {
		t.Fatal("started before validating every code")
	}
	w.SetProductsToTrack([]string{"00001", "00000", "00001"})
	if rows, err := w.Track(); err != nil || calls != 2 || rows[0].ProductID != "00000" {
		t.Fatal(rows, err, calls)
	}
	w.SetProductsToTrack(nil)
	if rows, err := w.Track(); err != nil || len(rows) != 0 || calls != 2 {
		t.Fatal(rows, err, calls)
	}
	local := NewWatch("Local", products, 1, 0, lookup)
	if rows, err := local.Track(); err != nil || len(rows) != len(products) {
		t.Fatal("bounded a local import", len(rows), err)
	}
}

func TestFailedFinalLookupDiscardsEarlierRows(t *testing.T) {
	products := map[string]Product{"00001": {NCCode: "00001"}, "00002": {NCCode: "00002"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := NewWatch("Pilot", products, 1, MaxWatch, func(ctx context.Context, p Product) ([]tracker.InventoryItem, error) {
		if p.NCCode == "00002" {
			cancel()
		}
		return []tracker.InventoryItem{{ProductID: p.NCCode}}, nil
	})
	if rows, err := w.TrackContext(ctx); rows != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("accepted a canceled result", rows, err)
	}
}

func TestCheckTimeIsPerProduct(t *testing.T) {
	var secondStarted time.Time
	products := map[string]Product{"00001": {NCCode: "00001"}, "00002": {NCCode: "00002"}}
	w := NewWatch("Pilot", products, 1, MaxWatch, func(_ context.Context, p Product) ([]tracker.InventoryItem, error) {
		if p.NCCode == "00002" {
			secondStarted = time.Now()
		}
		return nil, nil
	})
	if _, err := w.Track(); err != nil || w.CheckedAt("00001").IsZero() ||
		w.CheckedAt("00001").After(secondStarted) || w.CheckedAt("00002").Before(secondStarted) {
		t.Fatalf("wrong lookup times %v: %v", w.checked, err)
	}
	w.SetProductsToTrack(nil)
	if _, err := w.Track(); err != nil || !w.CheckedAt("00001").IsZero() {
		t.Fatal("cached product retained as a new check")
	}
}
