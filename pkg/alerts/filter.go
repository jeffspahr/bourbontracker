package alerts

import (
	"strings"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// FilterForSubscriber filters inventory items based on subscriber preferences
func FilterForSubscriber(items []tracker.InventoryItem, prefs Preferences) []tracker.InventoryItem {
	var filtered []tracker.InventoryItem

	for _, item := range items {
		if matchesPreferences(item, prefs) {
			filtered = append(filtered, item)
		}
	}

	return filtered
}

// matchesPreferences checks if an item matches all subscriber preferences
func matchesPreferences(item tracker.InventoryItem, prefs Preferences) bool {
	// State filter
	if len(prefs.States) > 0 && !contains(prefs.States, item.State) {
		return false
	}

	// County-only subscriptions stay local. When VA is explicitly selected,
	// Wake's county and listing filters apply only to NC items.
	if len(prefs.Counties) > 0 && (item.State == "NC" || len(prefs.States) == 0) && !contains(prefs.Counties, item.County) {
		return false
	}
	if item.State == "NC" && len(prefs.ListingTypes) > 0 && !contains(prefs.ListingTypes, item.ListingType) {
		return false
	}

	// Product name filter
	if len(prefs.Products) > 0 && !matchesProductFilter(item.ProductName, prefs.Products) {
		return false
	}

	// Product ID filter
	if len(prefs.ProductIDs) > 0 && !matchesProductIDFilter(item, prefs.ProductIDs) {
		return false
	}

	// Quantity threshold
	if item.Quantity < prefs.MinQuantity {
		return false
	}

	return true
}

// contains checks if a slice contains a string
func contains(slice []string, str string) bool {
	for _, s := range slice {
		if s == str {
			return true
		}
	}
	return false
}

// ForSubscriber applies event opt-ins before the inventory filters.
// Legacy subscriptions without alert_on receive only new arrivals.
func (changes *ComparisonResult) ForSubscriber(prefs Preferences) []AlertItem {
	var items []AlertItem
	if prefs.AlertOn == nil || prefs.AlertOn.NewProductAtStore {
		for _, item := range FilterForSubscriber(changes.NewItems, prefs) {
			items = append(items, AlertItem{InventoryItem: item})
		}
	}
	if prefs.AlertOn != nil && prefs.AlertOn.QuantityIncrease {
		for _, change := range changes.QuantityChanges {
			if change.Delta > 0 && matchesPreferences(change.Item, prefs) {
				items = append(items, AlertItem{InventoryItem: change.Item, PreviousQuantity: change.OldQuantity})
			}
		}
	}
	return items
}

var namePunctuation = strings.NewReplacer("'", "", "’", "", ".", "", " ", "")

func searchName(name string) string {
	return namePunctuation.Replace(strings.ToLower(tracker.NormalizeProductName(name)))
}

func matchesProductFilter(productName string, filters []string) bool {
	name := searchName(productName)
	for _, filter := range filters {
		if filter == "*" {
			return true
		}
		if term := searchName(filter); term != "" && strings.Contains(name, term) {
			return true
		}
	}
	return false
}

func matchesProductIDFilter(item tracker.InventoryItem, filterIDs []string) bool {
	if item.State != "NC" {
		return contains(filterIDs, item.ProductID)
	}
	for _, id := range filterIDs {
		if strings.TrimPrefix(item.ProductID, "wake-") == strings.TrimPrefix(id, "wake-") {
			return true
		}
	}
	return false
}
