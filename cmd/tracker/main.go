package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/nc/wake"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
	vaabc "github.com/jeffspahr/bourbontracker/pkg/va/abc"
)

var (
	storesFile     = flag.String("stores", "stores", "Path to stores file (VA ABC)")
	productsFile   = flag.String("products", "products.json", "Path to products file (VA ABC)")
	ncProductsFile = flag.String("nc-products", "nc-products.json", "Path to NC products file (Wake County)")
	outputVAFile   = flag.String("output-va", "inventory-va.json", "Path to VA output JSON file")
	outputNCFile   = flag.String("output-nc", "inventory-nc.json", "Path to NC output JSON file")
	enableVA       = flag.Bool("va", true, "Enable Virginia ABC tracker")
	enableWake     = flag.Bool("wake", false, "Enable Wake County NC tracker")
)

type inventoryOutput struct {
	label string
	path  string
	items []tracker.InventoryItem
}

func main() {
	flag.Parse()
	if *enableVA && *enableWake {
		vaPath, vaErr := filepath.Abs(*outputVAFile)
		ncPath, ncErr := filepath.Abs(*outputNCFile)
		if vaErr != nil || ncErr != nil || vaPath == ncPath || vaPath == ncPath+".empty" {
			log.Fatal("VA and NC require separate, valid output paths")
		}
	}

	var vaInventory []tracker.InventoryItem
	var ncInventory []tracker.InventoryItem
	var emptyListed map[string]time.Time
	emptyPath := *outputNCFile + ".empty"

	// Run VA tracker
	if *enableVA {
		va, err := vaabc.New(*storesFile, *productsFile)
		if err != nil {
			log.Fatalf("Failed to initialize VA ABC tracker: %v", err)
		}

		fmt.Fprintf(os.Stderr, "Running %s tracker...\n", va.Name())
		fmt.Fprintf(os.Stderr, "  Stores: %d\n", va.StoreCount())
		fmt.Fprintf(os.Stderr, "  Products: %d\n", len(va.ProductCodes()))

		startTime := time.Now()
		items, stats, err := va.TrackWithStats(context.Background())
		duration := time.Since(startTime)
		reportRequests(va.Name(), stats, duration)

		if err != nil {
			log.Fatalf("ERROR: %s tracker failed: %v\n", va.Name(), err)
		}

		fmt.Fprintf(os.Stderr, "  Completed in %v\n", duration)
		fmt.Fprintf(os.Stderr, "  Found %d items\n", len(items))

		vaInventory = items
	}

	// Run Wake County tracker
	if *enableWake {
		// Load existing NC inventory for caching
		existingNCInventory := loadExistingInventory(*outputNCFile)

		wakeTracker, err := wake.New(*ncProductsFile)
		if err != nil {
			log.Fatalf("Failed to initialize Wake County tracker: %v", err)
		}

		existingNCInventory = currentWakeInventory(existingNCInventory, wakeTracker.ProductCodes())
		var previousEmpty map[string]time.Time
		if existingNCInventory != nil {
			previousEmpty = loadEmptyListed(emptyPath)
		}
		productsToUpdate, reused := selectWakeProducts(wakeTracker, existingNCInventory, previousEmpty, time.Now())
		wakeTracker.SetProductsToTrack(productsToUpdate)

		fmt.Fprintf(os.Stderr, "Running %s tracker...\n", wakeTracker.Name())
		fmt.Fprintf(os.Stderr, "  Stores: %d\n", wakeTracker.StoreCount())
		fmt.Fprintf(os.Stderr, "  Products: %d (updating %d)\n", len(wakeTracker.ProductCodes()), len(productsToUpdate))
		fmt.Fprintf(os.Stderr, "  Cached empty Listed products: %d\n", len(reused))
		startTime := time.Now()
		items, stats, err := wakeTracker.TrackWithStats(context.Background())
		duration := time.Since(startTime)
		reportRequests(wakeTracker.Name(), stats, duration)

		if err != nil {
			log.Fatalf("ERROR: %s tracker failed; cached inventory unchanged: %v", wakeTracker.Name(), err)
		}
		fmt.Fprintf(os.Stderr, "  Completed in %v\n", duration)
		fmt.Fprintf(os.Stderr, "  Found %d items\n", len(items))

		// Track succeeds only when every selected product was refreshed. Include
		// successful zero-stock products when removing their previous records.
		ncInventory = mergeInventory(existingNCInventory, items, productsToUpdate)
		// Only a complete scan proves that a selected code with no rows is
		// empty. Date new entries from scan start so slow lookups never extend freshness.
		emptyListed = reused
		for _, code := range productsToUpdate {
			if wakeTracker.ListingType(code) == "Listed" {
				emptyListed[code] = startTime.UTC()
			}
		}
		for _, item := range items {
			delete(emptyListed, item.ProductID)
		}
	}

	if !*enableVA && !*enableWake {
		log.Fatal("No trackers enabled. Use -va or -wake flags.")
	}

	// Do not advance one regional snapshot if the other lookup failed.
	if *enableVA {
		if err := writeInventory(inventoryOutput{label: "VA", path: *outputVAFile, items: vaInventory}); err != nil {
			log.Fatalf("Failed to write VA inventory file: %v", err)
		}
	}
	if *enableWake {
		if err := writeInventory(inventoryOutput{label: "NC", path: *outputNCFile, items: ncInventory}); err != nil {
			log.Fatalf("Failed to write NC inventory file: %v", err)
		}
		data, err := json.Marshal(emptyListed)
		if err == nil {
			err = tracker.WriteSnapshot(emptyPath, data)
		}
		if err != nil {
			log.Printf("Warning: could not save Wake empty-result cache: %v", err)
		}
	}

	fmt.Fprintf(os.Stderr, "\n")
	totalItems := len(vaInventory) + len(ncInventory)
	fmt.Printf("Found %d items in stock across all trackers\n", totalItems)
	if *enableVA {
		fmt.Fprintf(os.Stderr, "  VA: %d items\n", len(vaInventory))
	}
	if *enableWake {
		fmt.Fprintf(os.Stderr, "  NC: %d items\n", len(ncInventory))
	}
}

// Report even a failed scan before the CLI exits. Keep product data and raw
// errors out of the job summary. A reporting failure must not affect stock.
func reportRequests(region string, stats tracker.RequestStats, elapsed time.Duration) {
	cooldown := stats.Cooldown.Round(time.Millisecond)
	elapsed = elapsed.Round(time.Millisecond)
	fmt.Fprintf(os.Stderr, "  %s — requests=%d retries=%d http_429=%d http_503=%d cooldown=%v elapsed=%v\n",
		region, stats.Requests, stats.Retries, stats.RateLimited, stats.Unavailable, cooldown, elapsed)
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
	if err == nil {
		// Each Actions step gets its own summary file. Append the first
		// region immediately in case the next region never finishes.
		var info os.FileInfo
		info, err = file.Stat()
		if err == nil && info.Size() == 0 {
			_, err = fmt.Fprintln(file, "| Region | Requests | Retries | HTTP 429 | HTTP 503 | Cooldown | Elapsed |\n|---|---:|---:|---:|---:|---:|---:|")
		}
		if err == nil {
			_, err = fmt.Fprintf(file, "| %s | %d | %d | %d | %d | %v | %v |\n",
				region, stats.Requests, stats.Retries, stats.RateLimited, stats.Unavailable, cooldown, elapsed)
		}
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		log.Printf("Warning: could not append request totals to the job summary: %v", err)
	}
}

func writeInventory(output inventoryOutput) error {
	if output.items == nil {
		output.items = []tracker.InventoryItem{}
	}
	inventoryJSON, err := json.MarshalIndent(output.items, "", "  ")
	if err != nil {
		return err
	}

	if err := tracker.WriteSnapshot(output.path, inventoryJSON); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "  Written to %s\n", output.path)
	return nil
}

// A missing or unreadable snapshot returns nil. A valid sold-out region returns a non-nil empty slice.
func loadExistingInventory(filename string) []tracker.InventoryItem {
	data, err := os.ReadFile(filename)
	if err != nil {
		fmt.Fprintf(os.Stderr, "No existing inventory found, will create fresh data\n")
		return nil
	}

	var inventory []tracker.InventoryItem
	if err := json.Unmarshal(data, &inventory); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse existing inventory: %v\n", err)
		return nil
	}

	return inventory
}

// A removed catalog entry is never queried again, so drop its stale rows before merging.
func currentWakeInventory(cache []tracker.InventoryItem, codes []string) []tracker.InventoryItem {
	active := make(map[string]bool)
	for _, code := range codes {
		active[code] = true
	}
	return slices.DeleteFunc(cache, func(item tracker.InventoryItem) bool {
		return item.State != "NC" || item.County != "Wake" || !active[item.ProductID]
	})
}

func loadEmptyListed(path string) map[string]time.Time {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	var empty map[string]time.Time
	if err == nil {
		err = json.Unmarshal(data, &empty)
	}
	if err != nil {
		log.Printf("Warning: ignoring unusable Wake empty-result cache: %v", err)
		return nil
	}
	return empty
}

// selectWakeProducts returns the codes to look up and only the empty results
// reused by this scan. Cache hits retain their original observation times.
func selectWakeProducts(wakeTracker *wake.Tracker, existingInventory []tracker.InventoryItem, empty map[string]time.Time, now time.Time) ([]string, map[string]time.Time) {
	// Only reuse observations made under the current listing. A type change
	// affects the map, subscriber filters and how long the stock stays fresh.
	productTimestamps := make(map[string]time.Time)
	reclassified := make(map[string]bool)

	for _, item := range existingInventory {
		// Only consider NC Wake County items
		if item.State != "NC" || item.County != "Wake" {
			continue
		}

		productID := item.ProductID
		if item.ListingType != wakeTracker.ListingType(productID) {
			reclassified[productID] = true
			continue
		}
		if ts, exists := productTimestamps[productID]; !exists || item.Timestamp.After(ts) {
			productTimestamps[productID] = item.Timestamp
		}
	}

	var updates []string
	reused := make(map[string]time.Time)
	for _, code := range wakeTracker.ProductCodes() {
		ts, stocked := productTimestamps[code]
		listed := wakeTracker.ListingType(code) == "Listed"
		if reclassified[code] {
			updates = append(updates, code)
			continue
		}
		ttl := time.Hour
		if listed {
			ttl = 24 * time.Hour
		}
		if age := now.Sub(ts); stocked && age >= 0 && age < ttl {
			continue
		}
		// Skip one ordinary six-hour check. Never hide an existing
		// stock row or slow down checks for scarce releases.
		checked, ok := empty[code]
		if !stocked && listed && ok && !checked.After(now) && now.Sub(checked) < 8*time.Hour {
			reused[code] = checked
			continue
		}
		updates = append(updates, code)
	}
	return updates, reused
}

// mergeInventory replaces only successfully refreshed Wake products, including
// those with zero stock. Call only after the entire selected refresh succeeds.
func mergeInventory(existing, new []tracker.InventoryItem, refreshedProducts []string) []tracker.InventoryItem {
	updatedProducts := make(map[string]bool)
	for _, code := range refreshedProducts {
		updatedProducts[code] = true
	}

	// Allocate only for retained items, without summing input lengths or
	// reserving space for records that will be discarded.
	merged := make([]tracker.InventoryItem, 0)
	for _, item := range existing {
		// Skip NC items that were updated
		if item.State == "NC" && item.County == "Wake" && updatedProducts[item.ProductID] {
			continue
		}
		// Keep VA items and NC items that weren't updated
		merged = append(merged, item)
	}

	// Add all new items
	merged = append(merged, new...)

	return merged
}
