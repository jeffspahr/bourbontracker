package durham

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// Do not invent a per-store zero for a board-wide response or a missing PLU.
func observe(product nc.Product, status int, rows []tracker.InventoryItem) nc.Observation {
	o := nc.Observation{
		Board: "Durham", ObservedAt: time.Now().UTC(), ProductID: product.NCCode,
		ProductName: product.DisplayName(), Listing: product.ListingType, Status: "out_of_stock",
	}
	if status == http.StatusNotFound {
		o.Status = "not_listed"
	}
	for _, row := range rows {
		o.ObservedAt = row.Timestamp
		o.PriceCents = row.PriceCents
		if row.Quantity > 0 {
			o.Status = "stocked"
		}
		o.Stores = append(o.Stores, nc.StoreCount{ID: row.StoreID, Quantity: row.Quantity, MixedUse: row.MixedUse})
	}
	return o
}

// SaveHistory carries forward a rolling ledger in the refresh artifact.
// Only successful requests from this scan contribute records. Cached entries
// and scans aborted by a provider never advance the observation clock.
func (t *Tracker) SaveHistory(dir string) error {
	if len(t.observations) == 0 {
		return nil
	}
	path := filepath.Join(dir, "durham-history.jsonl")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		return fmt.Errorf("incomplete Durham history in %s", path)
	}
	buf := bytes.NewBuffer(data)
	enc := json.NewEncoder(buf)
	for _, o := range t.observations {
		if err := enc.Encode(o); err != nil {
			return err
		}
	}
	if err := tracker.WriteSnapshot(path, buf.Bytes()); err != nil {
		return err
	}
	fmt.Printf("Durham history: %d new product observations\n", len(t.observations))
	t.observations = nil
	return nil
}
