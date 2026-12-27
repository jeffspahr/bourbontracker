package nc

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// MaxWatch bounds new live boards even for callers outside cmd/tracker.
const MaxWatch = 24

// Watch implements a sequential, all-or-nothing scan for boards that publish
// one product per lookup. Each board only supplies its own retrieval logic.
type Watch struct {
	name     string
	stores   int
	products map[string]Product
	selected []string
	checked  map[string]time.Time
	limit    int
	lookup   func(context.Context, Product) ([]tracker.InventoryItem, error)
}

// NewWatch shares selection, validation and cancellation across NC boards.
// Use a zero limit for the existing Wake catalog and local-only imports.
func NewWatch(name string, products map[string]Product, stores, limit int, lookup func(context.Context, Product) ([]tracker.InventoryItem, error)) *Watch {
	w := &Watch{name: name, stores: stores, products: products, limit: limit, lookup: lookup}
	w.selected = w.ProductCodes()
	return w
}

func (t *Watch) Name() string    { return t.name }
func (t *Watch) StoreCount() int { return t.stores }

func (t *Watch) ProductCodes() []string { return slices.Sorted(maps.Keys(t.products)) }

func (t *Watch) ListingType(code string) string { return t.products[code].ListingType }

// CheckedAt returns the time this lookup completed, even for empty responses.
func (t *Watch) CheckedAt(code string) time.Time { return t.checked[code] }

// SetProductsToTrack restricts the scan to distinct NC codes. An explicit
// empty selection means all requested products were served from the cache.
func (t *Watch) SetProductsToTrack(codes []string) {
	t.selected = slices.Clone(codes)
	slices.Sort(t.selected)
	t.selected = slices.Compact(t.selected)
}

func (t *Watch) Track() ([]tracker.InventoryItem, error) {
	return t.TrackContext(context.Background())
}

// TrackContext validates the whole selection before the first request.
func (t *Watch) TrackContext(ctx context.Context) ([]tracker.InventoryItem, error) {
	t.checked = nil
	if t.limit > 0 && len(t.selected) > t.limit {
		return nil, fmt.Errorf("select at most %d NC products before scanning %s", t.limit, t.name)
	}
	for _, code := range t.selected {
		if _, ok := t.products[code]; !ok {
			return nil, fmt.Errorf("unknown selected product %q", code)
		}
	}
	items := []tracker.InventoryItem{}
	checked := make(map[string]time.Time, len(t.selected))
	for _, code := range t.selected {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, err := t.lookup(ctx, t.products[code])
		if err != nil {
			return nil, fmt.Errorf("%s product %s: %w", t.name, code, err)
		}
		checked[code] = time.Now().UTC()
		items = append(items, rows...)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.checked = checked
	return items, nil
}
