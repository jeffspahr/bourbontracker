package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/nc/newhanover"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
	vaabc "github.com/jeffspahr/bourbontracker/pkg/va/abc"
)

var (
	storesFile     = flag.String("stores", "stores", "Path to stores file (VA ABC)")
	productsFile   = flag.String("products", "products.json", "Path to products file (VA ABC)")
	ncProductsFile = flag.String("nc-products", "nc-products.json", "Path to the shared NC product catalog")
	outputVAFile   = flag.String("output-va", "inventory-va.json", "Path to VA output JSON file")
	outputNCFile   = flag.String("output-nc", "inventory-nc.json", "Path to NC output JSON file")
	enableVA       = flag.Bool("va", true, "Enable Virginia ABC tracker")
	enableWake     = flag.Bool("wake", false, "Include Wake County (also selectable with -nc-boards)")
	ncBoards       = flag.String("nc-boards", "", "Comma-separated NC ABC boards ("+boardNames()+")")
	newHanoverDir  = flag.String("newhanover-dir", "", "Import local New Hanover ABC board records from this directory (offline only)")
	historyDir     = flag.String("nc-history-dir", "", "Existing directory for rolling NC board observations")
	ncWatch        = flag.String("nc-watch", "", "Up to 24 NC codes for new boards, comma-separated (defaults to a bourbon shortlist)")
)

type inventoryOutput struct {
	label string
	path  string
	items []tracker.InventoryItem
}

func main() {
	flag.Parse()
	boards, err := selectBoards(*ncBoards, *enableWake, *ncProductsFile, *ncWatch)
	if err != nil {
		log.Fatal(err)
	}
	var imported []tracker.InventoryItem
	if *newHanoverDir != "" {
		source, err := newhanover.New(*ncProductsFile, *newHanoverDir)
		if err != nil {
			log.Fatal(err)
		}
		imported, err = source.Track()
		if err != nil {
			log.Fatal(err)
		}
	}
	enableNC := len(boards) != 0 || *newHanoverDir != ""
	if !*enableVA && !enableNC {
		log.Fatal("No trackers enabled. Use -va, -wake, -nc-boards or -newhanover-dir.")
	}
	if *enableVA && enableNC {
		vaPath, vaErr := filepath.Abs(*outputVAFile)
		ncPath, ncErr := filepath.Abs(*outputNCFile)
		if vaErr != nil || ncErr != nil || vaPath == ncPath {
			log.Fatal("VA and NC require separate, valid output paths")
		}
	}

	var vaInventory []tracker.InventoryItem
	var ncInventory []tracker.InventoryItem

	// Check restrictions and cache integrity before contacting any board or VA.
	var state tracker.CheckState
	var previous []tracker.InventoryItem
	var statePath string
	if enableNC {
		state, statePath, err = tracker.LoadChecks(*outputNCFile)
		if err != nil {
			log.Fatal(err)
		}
		if err := checkBoardAccess(boards, state); err != nil {
			log.Fatal(err)
		}
		previous, err = loadExistingInventory(*outputNCFile)
		if err != nil {
			log.Fatal(err)
		}
	}

	// Run VA tracker
	if *enableVA {
		vaState, vaStatePath, err := tracker.LoadChecks(*outputVAFile)
		if err != nil {
			log.Fatal(err)
		}
		if stop := vaState["Virginia"].Stop; stop.Active() {
			log.Fatal(stop)
		}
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
			if saveErr := vaState.SaveStop(vaStatePath, "Virginia", err); saveErr != nil {
				log.Printf("Failed to preserve Virginia cooldown: %v", saveErr)
			}
			log.Fatalf("ERROR: %s tracker failed: %v\n", va.Name(), err)
		}

		fmt.Fprintf(os.Stderr, "  Completed in %v\n", duration)
		fmt.Fprintf(os.Stderr, "  Found %d items\n", len(items))

		vaInventory = items
	}

	if enableNC {
		ncInventory, err = refreshNC(context.Background(), boards, previous, state)
		if err != nil {
			// Persist server cooldowns even when the inventory cannot be published.
			if saveErr := state.Write(statePath); saveErr != nil {
				log.Printf("Failed to preserve NC cooldowns: %v", saveErr)
			}
			log.Fatalf("NC tracker failed; cached inventory unchanged: %v", err)
		}
		if *historyDir != "" {
			for _, board := range boards {
				if source, ok := board.source.(interface{ SaveHistory(string) error }); ok {
					if err := source.SaveHistory(*historyDir); err != nil {
						log.Fatalf("Failed to record %s history: %v", board.name, err)
					}
				}
			}
		}
		ncInventory = append(ncInventory, imported...)
	}

	// Do not advance one regional snapshot if the other lookup failed.
	if *enableVA {
		if err := writeInventory(inventoryOutput{label: "VA", path: *outputVAFile, items: vaInventory}); err != nil {
			log.Fatalf("Failed to write VA inventory file: %v", err)
		}
	}
	if enableNC {
		if err := writeInventory(inventoryOutput{label: "NC", path: *outputNCFile, items: ncInventory}); err != nil {
			log.Fatalf("Failed to write NC inventory file: %v", err)
		}
		if err := state.Write(statePath); err != nil {
			log.Fatalf("Failed to write NC check times: %v", err)
		}
	}

	fmt.Fprintf(os.Stderr, "\n")
	totalItems := len(vaInventory) + len(ncInventory)
	fmt.Printf("Found %d items in stock across all trackers\n", totalItems)
	if *enableVA {
		fmt.Fprintf(os.Stderr, "  VA: %d items\n", len(vaInventory))
	}
	if enableNC {
		fmt.Fprintf(os.Stderr, "  NC: %d items\n", len(ncInventory))
	}
}

func writeInventory(output inventoryOutput) error {
	if output.items == nil {
		output.items = []tracker.InventoryItem{}
	}
	// Leave room for Wake history under the Pages asset size limit.
	var inventoryJSON []byte
	var err error
	if output.label == "NC" {
		inventoryJSON, err = json.Marshal(output.items)
	} else {
		inventoryJSON, err = json.MarshalIndent(output.items, "", "  ")
	}
	if err != nil {
		return err
	}

	if err := tracker.WriteSnapshot(output.path, inventoryJSON); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "  Written to %s\n", output.path)
	return nil
}

// Only a missing file is a cold start. A damaged cache must not silently
// trigger thousands of requests and overwrite the prior snapshot.
func loadExistingInventory(filename string) ([]tracker.InventoryItem, error) {
	data, err := os.ReadFile(filename)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read inventory cache: %w", err)
	}
	var inventory []tracker.InventoryItem
	if err := json.Unmarshal(data, &inventory); err != nil || inventory == nil {
		return nil, fmt.Errorf("invalid inventory cache in %s: expected a JSON array of stock records", filename)
	}
	for i, row := range inventory {
		if row.State != "NC" || (row.Board == "" && row.County == "") || row.ProductID == "" || row.Quantity <= 0 {
			return nil, fmt.Errorf("invalid NC inventory cache entry %d in %s", i+1, filename)
		}
	}
	return inventory, nil
}

// A missing store row is not an observed zero. Compare only consecutive
// successful observations and break the chain after a missed refresh window.
func recordWakeHistory(item *tracker.InventoryItem, prior tracker.InventoryItem) {
	maxGap := 24 * time.Hour
	if item.ListingType == "Listed" {
		maxGap = 48 * time.Hour // Listed products have a 24-hour cache.
	}
	gap := item.Timestamp.Sub(prior.Timestamp)
	if prior.Timestamp.IsZero() || gap <= 0 || gap > maxGap {
		return
	}
	if prior.Quantity != item.Quantity {
		item.PreviousQuantity = prior.Quantity
		return
	}
	item.UnchangedSince = prior.Timestamp.Unix()
	if prior.UnchangedSince > 0 && prior.UnchangedSince < item.UnchangedSince {
		item.UnchangedSince = prior.UnchangedSince
	}
}
