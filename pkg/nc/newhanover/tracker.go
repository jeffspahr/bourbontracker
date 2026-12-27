// Package newhanover imports authorized copies of the ABC Go search and
// detail records. Live polling stopped after the board returned HTTP 403.
package newhanover

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
)

const baseURL = "https://nh.abcgo.app/"

type Tracker struct {
	*nc.Watch
	dir string
}

func New(productsFile, dir string) (*Tracker, error) {
	if dir == "" {
		return nil, fmt.Errorf("New Hanover is offline only; supply -newhanover-dir with authorized board records")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	t := &Tracker{dir: dir}
	catalog, err := nc.ReadCatalog(productsFile)
	if err != nil {
		return nil, err
	}
	var codes []string
	for _, entry := range entries {
		if code, ok := strings.CutSuffix(entry.Name(), ".details.json"); ok {
			if _, err := os.Stat(filepath.Join(dir, code+".search.json")); err != nil {
				return nil, fmt.Errorf("missing matching New Hanover search for %q: %w", code, err)
			}
		}
		if code, ok := strings.CutSuffix(entry.Name(), ".search.json"); ok {
			if _, exists := catalog[code]; !exists {
				return nil, fmt.Errorf("unknown New Hanover code %q", code)
			}
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		return nil, fmt.Errorf("no New Hanover search records in %s", dir)
	}
	t.Watch = nc.NewWatch("NC New Hanover County ABC", catalog, len(stores), 0, t.lookup)
	t.SetProductsToTrack(codes)
	return t, nil
}

// Use the same exact-code and total checks for every imported product, even
// when an earlier file for that code still has a fresh cache timestamp.
func (t *Tracker) read(ctx context.Context, code, kind string, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	file, err := os.OpenInRoot(t.dir, code+"."+kind+".json")
	if err != nil {
		return err
	}
	defer file.Close()
	const maxResponse = 128 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxResponse+1))
	if err != nil {
		return err
	}
	if len(data) > maxResponse {
		return fmt.Errorf("oversized %s record", kind)
	}
	if err := json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("invalid %s record: %w", kind, err)
	}
	return nil
}
