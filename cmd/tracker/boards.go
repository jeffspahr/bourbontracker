package main

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/nc/durham"
	"github.com/jeffspahr/bourbontracker/pkg/nc/wake"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

type boardTracker interface {
	tracker.Tracker
	SetProductsToTrack([]string)
	ListingType(string) string
	CheckedAt(string) time.Time
	TrackContext(context.Context) ([]tracker.InventoryItem, error)
}

type ncBoard struct {
	name   string
	source boardTracker
	codes  []string
}

// Keep regional output stable as independent ABC boards are added. The
// registry key is a CLI slug, the name also identifies the board in the UI.
var sources = map[string]struct {
	name string
	open func(string) (boardTracker, error)
}{
	"wake":   {"Wake", func(path string) (boardTracker, error) { return wake.New(path) }},
	"durham": {"Durham", func(path string) (boardTracker, error) { return durham.New(path) }},
}

func boardNames() string {
	return strings.Join(slices.Sorted(maps.Keys(sources)), ", ")
}

// Limit new boards to a small pilot. Never fan out over the state catalog.
//
//go:embed durham-watch.txt
var defaultWatch string

func selectBoards(names string, includeWake bool, path, watch string) ([]ncBoard, error) {
	selected := map[string]bool{}
	if includeWake {
		selected["wake"] = true
	}
	if names != "" {
		for _, raw := range strings.Split(names, ",") {
			id := strings.ToLower(strings.TrimSpace(raw))
			if _, ok := sources[id]; !ok {
				return nil, fmt.Errorf("unknown NC board %q (choose %s)", raw, boardNames())
			}
			selected[id] = true
		}
	}
	boards := make([]ncBoard, 0, len(selected))
	customWatch := watch != ""
	if !customWatch {
		watch = defaultWatch
	}
	usedWatch := false
	for _, id := range slices.Sorted(maps.Keys(selected)) {
		def := sources[id]
		source, err := def.open(path)
		if err != nil {
			return nil, fmt.Errorf("initialize %s: %w", def.name, err)
		}
		codes := source.ProductCodes()
		if id != "wake" {
			usedWatch = true
			allowed := make(map[string]bool, len(codes))
			for _, code := range codes {
				allowed[code] = true
			}
			codes = nil
			for _, raw := range strings.Split(watch, ",") {
				code := strings.TrimSpace(raw)
				if !allowed[code] {
					if customWatch {
						return nil, fmt.Errorf("unknown NC watch code %q", code)
					}
					continue
				}
				codes = append(codes, code)
			}
			slices.Sort(codes)
			codes = slices.Compact(codes)
			if len(codes) == 0 || len(codes) > nc.MaxWatch {
				return nil, fmt.Errorf("select 1 to %d catalog codes with -nc-watch", nc.MaxWatch)
			}
		}
		boards = append(boards, ncBoard{def.name, source, codes})
	}
	if customWatch && !usedWatch {
		return nil, fmt.Errorf("-nc-watch requires a board other than Wake")
	}
	return boards, nil
}

func checkBoardAccess(boards []ncBoard, state tracker.CheckState) error {
	for _, b := range boards {
		if stop := state[b.name].Stop; stop.Active() {
			return fmt.Errorf("%s: %w", b.name, stop)
		}
	}
	return nil
}

// Boards may fetch in parallel, but a failure cancels outstanding work.
// Publish no partial results or new negative cache entries on failure.
func refreshNC(ctx context.Context, boards []ncBoard, previous []tracker.InventoryItem, state tracker.CheckState) ([]tracker.InventoryItem, error) {
	if err := checkBoardAccess(boards, state); err != nil {
		return nil, err
	}
	// Keep a provider's denial out of the cancellation cause of other boards.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var first sync.Once
	var failure error
	type result struct {
		items []tracker.InventoryItem
		empty map[string]tracker.EmptyCheck
		err   error
	}
	results := make([]result, len(boards))
	var wg sync.WaitGroup
	for i, b := range boards {
		wg.Go(func() {
			r := &results[i]
			r.items, r.empty, r.err = b.refresh(ctx, previous, state[b.name].Empty)
			if r.err != nil {
				first.Do(func() {
					failure = fmt.Errorf("%s: %w", b.name, r.err)
					cancel()
				})
			}
		})
	}
	wg.Wait()
	if failure != nil {
		for i, r := range results {
			state.RecordStop(boards[i].name, r.err)
		}
		return nil, failure
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var inventory []tracker.InventoryItem
	for i, r := range results {
		state[boards[i].name] = tracker.BoardState{Empty: r.empty}
		inventory = append(inventory, r.items...)
	}
	return inventory, nil
}

func (b ncBoard) refresh(ctx context.Context, previous []tracker.InventoryItem, empty map[string]tracker.EmptyCheck) ([]tracker.InventoryItem, map[string]tracker.EmptyCheck, error) {
	existing := b.cachedStock(previous, empty)
	update := b.productsNeedingUpdate(existing, empty)
	log.Printf("%s: checking %d/%d products across %d stores", b.source.Name(), len(update), len(b.codes), b.source.StoreCount())
	if len(update) == 0 {
		log.Printf("%s: No products need updating (all data is fresh)", b.name)
	}
	b.source.SetProductsToTrack(update)
	rows, err := b.source.TrackContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	next := make(map[string]tracker.EmptyCheck)
	// Preserve recent checks for other codes in a different pilot snapshot.
	for code, v := range empty {
		if age := now.Sub(v.At); age >= 0 && age < 24*time.Hour {
			next[code] = v
		}
	}
	for _, code := range update {
		next[code] = tracker.EmptyCheck{At: b.source.CheckedAt(code), Listing: b.source.ListingType(code)}
	}
	merged := mergeInventory(b.name, existing, rows, update)
	for _, row := range merged {
		if !belongsTo(b.name, row) {
			return nil, nil, fmt.Errorf("unexpected board for store %s", row.StoreID)
		}
		delete(next, row.ProductID)
	}
	return merged, next, nil
}
