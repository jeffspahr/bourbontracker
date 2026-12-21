package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"slices"

	"github.com/jeffspahr/bourbontracker/pkg/alerts"
	"github.com/jeffspahr/bourbontracker/pkg/nc/wake"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

var (
	previousVAFile    = flag.String("previous-va", "", "Path to previous VA inventory JSON")
	previousNCFile    = flag.String("previous-nc", "", "Path to previous NC inventory JSON")
	currentVAFile     = flag.String("current-va", "", "Path to current VA inventory JSON")
	currentNCFile     = flag.String("current-nc", "", "Path to current NC inventory JSON")
	ncBaseline        = flag.String("baseline-nc-products", "", "Prior NC catalog for the first expanded scan only")
	subscriptionsFile = flag.String("subscriptions", "", "Path to subscriptions config file")
	validateOnly      = flag.Bool("validate-config", false, "Validate subscriptions and exit without sending")
	dryRun            = flag.Bool("dry-run", false, "Print email preview instead of sending")
)

func main() {
	flag.Parse()

	if *validateOnly {
		config, err := alerts.LoadConfig(*subscriptionsFile)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Valid config: %d subscribers (%d enabled)\n", len(config.Subscribers), len(alerts.GetEnabledSubscribers(config)))
		return
	}

	previousVA, currentVA := regionPair("VA", *previousVAFile, *currentVAFile)
	previousNC, currentNC := regionPair("NC", *previousNCFile, *currentNCFile)
	previous := append(previousVA, previousNC...)
	current := append(currentVA, currentNC...)

	// Detect changes
	changes := alerts.DetectChanges(previous, current)
	if err := baselineNewNCProducts(changes, previousNC, *ncBaseline); err != nil {
		log.Printf("Skipping NC arrivals, catalog unavailable: %v", err)
	}

	log.Printf("Detected %d new items, %d removed items, %d quantity changes",
		len(changes.NewItems), len(changes.RemovedItems), len(changes.QuantityChanges))

	if len(changes.NewItems) == 0 && len(changes.QuantityChanges) == 0 {
		log.Println("No new items or quantity changes detected - no alerts to send")
		return
	}

	// Load subscriptions config
	if *subscriptionsFile == "" {
		log.Println("No subscriptions file specified (-subscriptions flag)")
		log.Println("Use -subscriptions to enable multi-user alerts")
		return
	}

	config, err := alerts.LoadConfig(*subscriptionsFile)
	if err != nil {
		log.Fatalf("Failed to load subscriptions config: %v", err)
	}

	if !config.Mailgun.Enabled && !*dryRun {
		log.Println("Mail delivery disabled in subscriptions config")
		return
	}
	subscribers := alerts.GetEnabledSubscribers(config)
	log.Printf("Loaded %d enabled subscriber(s)", len(subscribers))

	if len(subscribers) == 0 {
		log.Println("No enabled subscribers - no alerts to send")
		return
	}

	// Filter changes for each subscriber based on their preferences
	itemsPerSubscriber := make(map[string][]alerts.AlertItem)
	totalMatches := 0

	for _, sub := range subscribers {
		filtered := changes.ForSubscriber(sub.Preferences)
		if len(filtered) > 0 {
			itemsPerSubscriber[sub.ID] = filtered
			totalMatches += len(filtered)
			log.Printf("Subscriber %s: %d matching items", sub.ID, len(filtered))
		} else {
			log.Printf("Subscriber %s: no matches", sub.ID)
		}
	}

	if totalMatches == 0 {
		log.Println("No items matched any subscriber preferences - no alerts to send")
		return
	}

	// Dry run mode: print previews instead of sending
	if *dryRun {
		log.Println("\n=== DRY RUN MODE - Email Previews ===")
		for _, sub := range subscribers {
			items, ok := itemsPerSubscriber[sub.ID]
			if !ok || len(items) == 0 {
				continue
			}

			fmt.Printf("\n--- Email for %s (%s) ---\n", sub.ID, sub.Email)
			fmt.Printf("Subject: %s\n", alerts.Subject(len(items)))
			fmt.Printf("Items:\n")
			for _, item := range items {
				change := "new at store"
				if item.PreviousQuantity > 0 {
					change = fmt.Sprintf("up from %d", item.PreviousQuantity)
				}
				fmt.Printf("  - %s (%s, %d bottles, %s)\n", item.ProductName, item.StoreID, item.Quantity, change)
			}
		}
		return
	}

	// Create mailer
	mailer, err := alerts.NewMailer(config.Mailgun.FromEmail, config.Mailgun.FromName)
	if err != nil {
		log.Fatalf("Failed to initialize mailer: %v", err)
	}

	// Send alerts
	if err := mailer.SendAlertBatch(subscribers, itemsPerSubscriber); err != nil {
		log.Printf("Warning: Some emails failed to send: %v", err)
		os.Exit(1)
	}

	log.Println("Alert batch complete")
}

// A first observation of a newly tracked code says nothing about when it
// arrived. Preserve real restocks, including codes previously sold out everywhere.
func baselineNewNCProducts(changes *alerts.ComparisonResult, previousNC []tracker.InventoryItem, path string) error {
	if path == "" {
		return nil
	}
	catalog, err := wake.ReadCatalog(path)
	stocked := make(map[string]bool)
	for _, item := range previousNC {
		stocked[item.ProductID] = true
	}
	changes.NewItems = slices.DeleteFunc(changes.NewItems, func(item tracker.InventoryItem) bool {
		_, tracked := catalog[item.ProductID]
		return item.State == "NC" && (err != nil || (!tracked && !stocked[item.ProductID]))
	})
	return err
}

// Compare regions independently so a missing baseline never turns an entire
// state's current inventory into new arrivals.
func regionPair(state, previousPath, currentPath string) ([]tracker.InventoryItem, []tracker.InventoryItem) {
	if previousPath == "" || currentPath == "" {
		return nil, nil
	}
	previous, err := tracker.ReadInventory(previousPath, state)
	if err != nil {
		log.Printf("Skipping %s alerts, previous inventory unavailable: %v", state, err)
		return nil, nil
	}
	current, err := tracker.ReadInventory(currentPath, state)
	if err != nil {
		log.Printf("Skipping %s alerts, current inventory unavailable: %v", state, err)
		return nil, nil
	}
	return previous, current
}
