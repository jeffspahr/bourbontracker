package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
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
	// A valid sold-out region is an empty array. Only nil indicates a
	// requested comparison could not be made.
	incomplete := (*previousVAFile != "" && previousVA == nil) ||
		(*previousNCFile != "" && previousNC == nil)
	previous := append(previousVA, previousNC...)
	current := append(currentVA, currentNC...)

	// Detect changes
	changes := alerts.DetectChanges(previous, current)
	if err := baselineNewNCProducts(changes, previousNC, *ncBaseline); err != nil {
		log.Printf("Skipping NC arrivals, catalog unavailable: %v", err)
		incomplete = true
	}

	log.Printf("Detected %d new items, %d removed items, %d quantity changes",
		len(changes.NewItems), len(changes.RemovedItems), len(changes.QuantityChanges))

	if err := notify(changes, *subscriptionsFile, *dryRun); err != nil {
		log.Fatal(err)
	}
	if incomplete {
		log.Fatal("One or more alert comparisons were skipped")
	}
}

func notify(changes *alerts.ComparisonResult, subscriptions string, preview bool) error {
	if subscriptions == "" {
		log.Println("No subscriptions file specified (-subscriptions flag)")
		log.Println("Use -subscriptions to enable multi-user alerts")
		return nil
	}

	config, err := alerts.LoadConfig(subscriptions)
	if err != nil {
		// Validation errors can contain private subscriber data.
		return errors.New("could not load subscriptions. Run scripts/validate-subscriptions.sh privately for details")
	}

	if !config.Mailgun.Enabled && !preview {
		log.Println("Mail delivery disabled in subscriptions config")
		return nil
	}
	if len(changes.NewItems) == 0 && len(changes.QuantityChanges) == 0 {
		log.Println("No new items or quantity changes detected - no alerts to send")
		return nil
	}
	subscribers := alerts.GetEnabledSubscribers(config)
	log.Printf("Loaded %d enabled subscriber(s)", len(subscribers))

	if len(subscribers) == 0 {
		log.Println("No enabled subscribers - no alerts to send")
		return nil
	}

	// Filter changes for each subscriber based on their preferences
	itemsPerSubscriber := make(map[string][]alerts.AlertItem)
	for _, sub := range subscribers {
		filtered := changes.ForSubscriber(sub.Preferences)
		if len(filtered) > 0 {
			itemsPerSubscriber[sub.ID] = filtered
		}
	}

	if len(itemsPerSubscriber) == 0 {
		log.Println("No items matched any subscriber preferences - no alerts to send")
		return nil
	}

	// Dry run mode: print previews instead of sending
	if preview {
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
		return nil
	}

	// Create mailer
	mailer, err := alerts.NewMailer(config.Mailgun.FromEmail, config.Mailgun.FromName)
	if err != nil {
		return fmt.Errorf("failed to initialize mailer: %w", err)
	}
	return mailer.SendAlertBatch(subscribers, itemsPerSubscriber)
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
