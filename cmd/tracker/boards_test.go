package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/boardhttp"
	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

func TestBoardSelection(t *testing.T) {
	file := filepath.Join(t.TempDir(), "catalog.json")
	var entries, codes []string
	for n := 1; n <= nc.MaxWatch+1; n++ {
		code := fmt.Sprintf("%05d", n)
		codes = append(codes, code)
		entries = append(entries, fmt.Sprintf(`{"nc_code":%q,"brand_name":"B","listing_type":"Listed"}`, code))
	}
	entries = append(entries, `{"nc_code":"18366","brand_name":"Buffalo Trace","listing_type":"Allocation"}`)
	writeFile(t, file, "["+strings.Join(entries, ",")+"]")
	boards, err := selectBoards("Durham, wake,durham", true, file, "")
	if err != nil || len(boards) != 2 || boards[0].name != "Durham" || !slices.Equal(boards[0].codes, []string{"18366"}) || len(boards[1].codes) != len(entries) {
		t.Fatal(boards, err)
	}
	boards, err = selectBoards("durham", false, file, "00001, 00002,00001")
	if err != nil || len(boards) != 1 || !slices.Equal(boards[0].codes, []string{"00001", "00002"}) {
		t.Fatal(boards, err)
	}
	for _, tc := range []struct{ boards, watch string }{
		{"invalid", ""}, {"wake,", ""}, {"wake", "00001"}, {"durham", "1"}, {"durham", "unknown"}, {"durham", strings.Join(codes, ",")},
	} {
		if _, err := selectBoards(tc.boards, false, file, tc.watch); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
}

type fakeSource struct {
	boardTracker
	name     string
	selected []string
	run      func(context.Context) ([]tracker.InventoryItem, error)
}

func (s *fakeSource) CheckedAt(string) time.Time        { return time.Now() }
func (s *fakeSource) Name() string                      { return s.name }
func (s *fakeSource) StoreCount() int                   { return 1 }
func (s *fakeSource) ListingType(string) string         { return "Allocation" }
func (s *fakeSource) SetProductsToTrack(codes []string) { s.selected = codes }
func (s *fakeSource) TrackContext(ctx context.Context) ([]tracker.InventoryItem, error) {
	if len(s.selected) == 0 {
		return nil, nil
	}
	return s.run(ctx)
}

func TestConcurrentBoardsKeepIndependentHistoryAndEmptyResults(t *testing.T) {
	old := tracker.InventoryItem{State: "NC", County: "Wake", ProductID: "18366", ListingType: "Allocation", Quantity: 12, StoreID: "1", Timestamp: time.Now().Add(-7 * time.Hour)}
	other := old
	other.County = "Durham"
	next := other
	next.Board = "Durham"
	next.Quantity = 4
	next.Timestamp = time.Now()
	// Force the requests to overlap. Each board must see only its own cache.
	started := make(chan struct{})
	wake := &fakeSource{name: "Wake", run: func(ctx context.Context) ([]tracker.InventoryItem, error) {
		select {
		case <-started:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	durham := &fakeSource{name: "Durham", run: func(context.Context) ([]tracker.InventoryItem, error) {
		close(started)
		return []tracker.InventoryItem{next}, nil
	}}
	boards := []ncBoard{{"Wake", wake, []string{"18366"}}, {"Durham", durham, []string{"18366"}}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	state := tracker.CheckState{}
	got, err := refreshNC(ctx, boards, []tracker.InventoryItem{old, other}, state)
	if err != nil || len(got) != 1 || got[0].Quantity != 4 || got[0].PreviousQuantity != 0 || got[0].Board != "Durham" || len(state["Wake"].Empty) != 1 || len(state["Durham"].Empty) != 0 {
		t.Fatal(got, err, state)
	}
	path := filepath.Join(t.TempDir(), "cache.state")
	if err := state.Write(path); err != nil {
		t.Fatal(err)
	}
	state, err = tracker.ReadCheckState(path)
	if err != nil {
		t.Fatal(err)
	}
	// A valid positive row takes precedence over mismatched older state.
	state["Durham"] = tracker.BoardState{Empty: map[string]tracker.EmptyCheck{"18366": {At: next.Timestamp.Add(-time.Minute), Listing: "Allocation"}}}
	again, err := refreshNC(ctx, boards, got, state)
	if len(state["Durham"].Empty) != 0 {
		t.Fatal("retained conflicting empty check")
	}
	if err != nil || !slices.Equal(again, got) || len(wake.selected) != 0 || len(durham.selected) != 0 {
		t.Fatal(again, err, wake.selected, durham.selected)
	}
	// Misses expire and never survive a change of listing.
	for _, stale := range []tracker.EmptyCheck{
		{At: time.Now().Add(-2 * time.Hour), Listing: "Allocation"},
		{At: time.Now(), Listing: "Listed"},
		{At: time.Now().Add(time.Hour), Listing: "Allocation"},
	} {
		if got := boards[0].productsNeedingUpdate(got, map[string]tracker.EmptyCheck{"18366": stale}); len(got) != 1 {
			t.Fatal("reused invalid negative check", stale)
		}
	}
}

func TestBoardReconcilesSelloutsAcrossSnapshots(t *testing.T) {
	const code = "18366"
	now := time.Now()
	for _, tc := range []struct {
		name                    string
		stockAge, emptyAge      time.Duration
		listing                 string
		wantLookup, wantSoldOut bool
	}{
		{"newer sellout", time.Hour, time.Minute, "Allocation", false, true},
		{"newer sellout over expired stock", 8 * time.Hour, time.Hour, "Allocation", false, true},
		{"older sellout", time.Minute, time.Hour, "Allocation", false, false},
		{"same timestamp", time.Minute, time.Minute, "Allocation", false, false},
		{"future sellout", time.Hour, -time.Minute, "Allocation", false, false},
		{"expired sellout", 8 * time.Hour, 7 * time.Hour, "Allocation", true, false},
		{"different listing", time.Hour, time.Minute, "Listed", false, false},
		{"different listing over expired stock", 8 * time.Hour, time.Minute, "Listed", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stock := tracker.InventoryItem{
				State: "NC", Board: "Durham", ProductID: code, ListingType: "Allocation",
				StoreID: "1", Quantity: 4, Timestamp: now.Add(-tc.stockAge),
			}
			second := stock
			second.StoreID = "2"
			previous := []tracker.InventoryItem{stock, second}
			sellout := tracker.EmptyCheck{At: now.Add(-tc.emptyAge), Listing: tc.listing}
			state := tracker.CheckState{"Durham": {Empty: map[string]tracker.EmptyCheck{code: sellout}}}
			fresh := stock
			fresh.Timestamp, fresh.Quantity = now, 9
			source := &fakeSource{name: "Durham", run: func(context.Context) ([]tracker.InventoryItem, error) {
				return []tracker.InventoryItem{fresh}, nil
			}}
			boards := []ncBoard{{"Durham", source, []string{code}}}
			got, err := refreshNC(t.Context(), boards, previous, state)
			if err != nil || (len(source.selected) > 0) != tc.wantLookup {
				t.Fatalf("lookups=%v, err=%v", source.selected, err)
			}
			if tc.wantSoldOut {
				if len(got) != 0 || state["Durham"].Empty[code] != sellout {
					t.Fatalf("sold-out observation lost: rows=%v checks=%v", got, state)
				}
				return
			}
			want := []tracker.InventoryItem{stock, second}
			if tc.wantLookup {
				want = []tracker.InventoryItem{fresh}
			}
			if !slices.Equal(got, want) || len(state["Durham"].Empty) != 0 {
				t.Fatalf("rows=%v, checks=%v, want=%v", got, state, want)
			}
		})
	}
}

func TestBoardCooldownSurvivesFailureAndPreventsNetwork(t *testing.T) {
	started := make(chan struct{})
	limited := &boardhttp.Cooldown{Host: "example.test", Status: 429, Until: time.Now().Add(24 * time.Hour)}
	a := &fakeSource{name: "A", run: func(ctx context.Context) ([]tracker.InventoryItem, error) {
		close(started)
		<-ctx.Done()
		return nil, context.Cause(ctx)
	}}
	b := &fakeSource{name: "B", run: func(context.Context) ([]tracker.InventoryItem, error) {
		<-started
		return nil, fmt.Errorf("request: %w", limited)
	}}
	boards := []ncBoard{{"A", a, []string{"18366"}}, {"B", b, []string{"18366"}}}
	state := tracker.CheckState{"B": {Empty: map[string]tracker.EmptyCheck{"00026": {Listing: "Listed", At: time.Now()}}}}
	got, err := refreshNC(t.Context(), boards, nil, state)
	if state["A"].Stop != nil || !errors.Is(err, limited) || got != nil || len(state["B"].Empty) != 1 || !state["B"].Stop.Until.Equal(limited.Until) {
		t.Fatal(got, err, state)
	}
	path := filepath.Join(t.TempDir(), "cache.state")
	if err := state.Write(path); err != nil {
		t.Fatal(err)
	}
	state, err = tracker.ReadCheckState(path)
	if err != nil {
		t.Fatal(err)
	}
	a.run = func(context.Context) ([]tracker.InventoryItem, error) {
		t.Error("unexpected network during backoff")
		return nil, nil
	}
	b.run = a.run
	if _, err = refreshNC(t.Context(), boards, nil, state); err == nil || !strings.Contains(err.Error(), "retry no earlier") {
		t.Fatal(err)
	}
	writeFile(t, path, `null`)
	if _, err = tracker.ReadCheckState(path); err == nil {
		t.Fatal("discarded invalid cooldown state")
	}
}

func TestMunicipalBoardDistinctFromCounty(t *testing.T) {
	item := tracker.InventoryItem{State: "NC", County: "Example", Board: "Municipal"}
	if belongsTo("Example", item) || !belongsTo("Municipal", item) {
		t.Fatal(item)
	}
}

func TestDurhamProductionWatch(t *testing.T) {
	boards, err := selectBoards("durham", false, "../../nc-products.json", strings.TrimSpace(defaultWatch))
	if err != nil || len(boards) != 1 || len(boards[0].codes) != 15 {
		t.Fatalf("default watch must have exactly 15 distinct known codes: %v %v", boards, err)
	}
}
