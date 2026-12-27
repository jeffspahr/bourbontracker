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

type observation struct {
	Board       string       `json:"board"`
	ObservedAt  time.Time    `json:"observedAt"`
	ProductID   string       `json:"productId"`
	ProductName string       `json:"productName"`
	Listing     string       `json:"listing"`
	Status      string       `json:"status"`
	PriceCents  int          `json:"priceCents,omitempty"`
	Stores      []storeCount `json:"stores,omitempty"`
}

type storeCount struct {
	ID       string `json:"id"`
	Quantity int    `json:"quantity"`
	MixedUse bool   `json:"mixedUse,omitempty"`
}

// Do not invent a per-store zero for a board-wide response or a missing PLU.
func observe(product nc.Product, status int, rows []tracker.InventoryItem) observation {
	o := observation{
		Board: "Durham", ObservedAt: time.Now().UTC(), ProductID: product.NCCode,
		ProductName: productName(product), Listing: product.ListingType, Status: "out_of_stock",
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
		o.Stores = append(o.Stores, storeCount{row.StoreID, row.Quantity, row.MixedUse})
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
