// Legacy Virginia-only entry point. The map uses ./cmd/tracker and regional files.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
	"github.com/jeffspahr/bourbontracker/pkg/va/abc"
)

// PayloadOut retains the original inventory.json schema, including numeric store IDs.
type PayloadOut struct {
	Timestamp   string           `json:"@timestamp"`
	ProductName string           `json:"bt.productName"`
	ProductID   string           `json:"bt.productId"`
	Geo         tracker.Location `json:"geo.location"`
	Quantity    int              `json:"bt.quantity"`
	StoreID     int              `json:"bt.storeId"`
	StoreURL    string           `json:"bt.storeurl"`
}

func main() {
	va, err := abc.New("stores", "products.json")
	if err != nil {
		log.Fatal(err)
	}
	items, err := va.Track()
	if err != nil {
		log.Fatal(err)
	}
	data, err := legacyInventory(items)
	if err != nil {
		log.Fatal(err)
	}
	if err := tracker.WriteSnapshot("inventory.json", data); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Found %d items in stock across all stores\n", len(items))
}

func legacyInventory(items []tracker.InventoryItem) ([]byte, error) {
	output := make([]PayloadOut, 0, len(items))
	for _, item := range items {
		id, err := strconv.Atoi(item.StoreID)
		if err != nil {
			return nil, err
		}
		output = append(output, PayloadOut{
			Timestamp: item.Timestamp.Format(time.RFC3339), ProductName: item.ProductName,
			ProductID: item.ProductID, Geo: item.Location, Quantity: item.Quantity,
			StoreID: id, StoreURL: item.StoreURL,
		})
	}
	return json.MarshalIndent(output, "", "  ")
}
