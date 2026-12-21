package main

import (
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
		if vaErr != nil || ncErr != nil || vaPath == ncPath {
			log.Fatal("VA and NC require separate, valid output paths")
		}
	}

	var vaInventory []tracker.InventoryItem
	var ncInventory []tracker.InventoryItem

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
		items, err := va.Track()
		duration := time.Since(startTime)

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
		// Determine which products need updating based on age and listing type
		productsToUpdate := getProductsNeedingUpdate(wakeTracker, existingNCInventory)
		wakeTracker.SetProductsToTrack(productsToUpdate)

		fmt.Fprintf(os.Stderr, "Running %s tracker...\n", wakeTracker.Name())
		fmt.Fprintf(os.Stderr, "  Stores: %d\n", wakeTracker.StoreCount())
		fmt.Fprintf(os.Stderr, "  Products: %d (updating %d)\n", len(wakeTracker.ProductCodes()), len(productsToUpdate))

		startTime := time.Now()
		items, err := wakeTracker.Track()
		duration := time.Since(startTime)

		if err != nil {
			log.Fatalf("ERROR: %s tracker failed; cached inventory unchanged: %v", wakeTracker.Name(), err)
		}
		fmt.Fprintf(os.Stderr, "  Completed in %v\n", duration)
		fmt.Fprintf(os.Stderr, "  Found %d items\n", len(items))

		// Track succeeds only when every selected product was refreshed. Include
		// successful zero-stock products when removing their previous records.
		ncInventory = mergeInventory(existingNCInventory, items, productsToUpdate)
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

// loadExistingInventory loads the existing inventory file
func loadExistingInventory(filename string) []tracker.InventoryItem {
	data, err := os.ReadFile(filename)
	if err != nil {
		// File doesn't exist or can't be read, return empty inventory
		fmt.Fprintf(os.Stderr, "No existing inventory found, will create fresh data\n")
		return []tracker.InventoryItem{}
	}

	var inventory []tracker.InventoryItem
	if err := json.Unmarshal(data, &inventory); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to parse existing inventory: %v\n", err)
		return []tracker.InventoryItem{}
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

// getProductsNeedingUpdate determines which NC products need updating
func getProductsNeedingUpdate(wakeTracker *wake.Tracker, existingInventory []tracker.InventoryItem) []string {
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

	// Determine which products need updating
	var productsToUpdate []string
	now := time.Now()

	// Load NC products to get all product codes
	allProducts := wakeTracker.ProductCodes()

	for _, ncCode := range allProducts {
		timestamp, exists := productTimestamps[ncCode]
		if !exists || reclassified[ncCode] {
			productsToUpdate = append(productsToUpdate, ncCode)
			continue
		}

		age := now.Sub(timestamp)

		// "Listed" products: update every 24 hours
		// Other types (Limited, Allocation, Barrel, Christmas): update every hour
		ttl := time.Hour
		if wakeTracker.ListingType(ncCode) == "Listed" {
			ttl = 24 * time.Hour
		}
		if age < 0 || age >= ttl {
			productsToUpdate = append(productsToUpdate, ncCode)
		}
	}

	return productsToUpdate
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
