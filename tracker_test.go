package main

import (
	"encoding/json"
	"testing"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

func TestLegacyInventory(t *testing.T) {
	empty, err := legacyInventory(nil)
	if err != nil || string(empty) != "[]" {
		t.Fatalf("empty: %s, %v", empty, err)
	}
	data, err := legacyInventory([]tracker.InventoryItem{{StoreID: "32", ProductID: "018006", Quantity: 3}})
	if err != nil {
		t.Fatal(err)
	}
	var output []map[string]json.RawMessage
	if err := json.Unmarshal(data, &output); err != nil {
		t.Fatal(err)
	}
	if len(output) != 1 || len(output[0]) != 7 || string(output[0]["bt.storeId"]) != "32" || string(output[0]["bt.productId"]) != `"018006"` {
		t.Fatalf("unexpected legacy schema: %s", data)
	}
}
