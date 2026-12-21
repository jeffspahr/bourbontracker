package tracker

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// ReadInventory distinguishes a valid empty region ([]) from an unavailable
// snapshot. Only a usable snapshot may become a cache or an alert baseline.
func ReadInventory(path, state string) ([]InventoryItem, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var items []InventoryItem
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, err
	}
	if items == nil {
		return nil, fmt.Errorf("expected an inventory array")
	}
	for i, item := range items {
		if item.State != state || item.ProductID == "" || item.StoreID == "" || item.Quantity <= 0 {
			return nil, fmt.Errorf("invalid %s inventory row %d", state, i+1)
		}
	}
	return items, nil
}

// WriteSnapshot publishes a complete file in one rename, keeping concurrent
// readers and the previous cache safe if writing or closing the file fails.
func WriteSnapshot(path string, data []byte) error {
	mode := os.FileMode(0644)
	if old, err := os.Stat(path); err == nil {
		mode = old.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".inventory-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Chmod(mode)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
