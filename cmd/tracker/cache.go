package main

import (
	"slices"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// Legacy snapshots identify the board by county. A municipal board can
// now have its own identity even if it shares a county with another board.
func belongsTo(board string, item tracker.InventoryItem) bool {
	if item.State != "NC" {
		return false
	}
	if item.Board != "" {
		return item.Board == board
	}
	return item.County == board
}

// A removed catalog entry is never queried again, so drop its stale rows before merging.
func currentBoardInventory(board string, cache []tracker.InventoryItem, codes []string) []tracker.InventoryItem {
	active := make(map[string]bool)
	for _, code := range codes {
		active[code] = true
	}
	var rows []tracker.InventoryItem
	for _, item := range cache {
		if belongsTo(board, item) && active[item.ProductID] {
			rows = append(rows, item)
		}
	}
	return rows
}

func (b ncBoard) fresh(listing string, age time.Duration) bool {
	ttl := 6 * time.Hour
	if listing == "Listed" {
		ttl = 24 * time.Hour
	} else if b.name == "Wake" {
		ttl = time.Hour
	}
	return age >= 0 && age < ttl
}

// Another snapshot in this directory may have confirmed a sellout since
// these rows were written. Reconcile it before selecting network lookups.
func (b ncBoard) cachedStock(previous []tracker.InventoryItem, empty map[string]tracker.EmptyCheck) []tracker.InventoryItem {
	rows := currentBoardInventory(b.name, previous, b.codes)
	now := time.Now()
	return slices.DeleteFunc(rows, func(row tracker.InventoryItem) bool {
		check, ok := empty[row.ProductID]
		return ok && check.Listing == row.ListingType && check.Listing == b.source.ListingType(row.ProductID) &&
			check.At.After(row.Timestamp) && b.fresh(check.Listing, now.Sub(check.At))
	})
}

// Check a product independently on each board, including explicit sold-out results.
func (b ncBoard) productsNeedingUpdate(existingInventory []tracker.InventoryItem, empty map[string]tracker.EmptyCheck) []string {
	// Only reuse observations made under the current listing. A type change
	// affects the map and how long the stock stays fresh.
	productTimestamps := make(map[string]time.Time)
	reclassified := make(map[string]bool)

	for _, item := range existingInventory {
		if !belongsTo(b.name, item) {
			continue
		}

		productID := item.ProductID
		if item.ListingType != b.source.ListingType(productID) {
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

	for _, ncCode := range b.codes {
		timestamp, exists := productTimestamps[ncCode]
		if check, ok := empty[ncCode]; !exists && ok && check.Listing == b.source.ListingType(ncCode) {
			timestamp, exists = check.At, true
		}
		if !exists || reclassified[ncCode] || !b.fresh(b.source.ListingType(ncCode), now.Sub(timestamp)) {
			productsToUpdate = append(productsToUpdate, ncCode)
		}
	}

	return productsToUpdate
}

// mergeInventory replaces only successfully refreshed board products, including
// those with zero stock. Call only after the entire selected refresh succeeds.
func mergeInventory(board string, existing, new []tracker.InventoryItem, refreshedProducts []string) []tracker.InventoryItem {
	updatedProducts := make(map[string]bool)
	for _, code := range refreshedProducts {
		updatedProducts[code] = true
	}

	type stockKey struct{ product, store string }
	previous := make(map[stockKey]tracker.InventoryItem)
	// Allocate only for retained items, without summing input lengths or
	// reserving space for records that will be discarded.
	merged := make([]tracker.InventoryItem, 0)
	for _, item := range existing {
		// Skip NC items that were updated
		if belongsTo(board, item) && updatedProducts[item.ProductID] {
			previous[stockKey{item.ProductID, item.StoreID}] = item
			continue
		}
		// Keep VA items and NC items that weren't updated
		merged = append(merged, item)
	}

	for _, item := range new {
		prior, ok := previous[stockKey{item.ProductID, item.StoreID}]
		if ok && board == "Wake" && belongsTo(board, item) && item.ListingType == prior.ListingType {
			recordWakeHistory(&item, prior)
		}
		merged = append(merged, item)
	}

	return merged
}
