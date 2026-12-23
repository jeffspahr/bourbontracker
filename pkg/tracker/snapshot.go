package tracker

import (
	"os"
	"path/filepath"
)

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
