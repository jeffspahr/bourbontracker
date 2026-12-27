// Package durham reads public Durham County ABC retail inventory by NC code.
package durham

import (
	"context"
	"net/http"
	"slices"

	"github.com/jeffspahr/bourbontracker/pkg/boardhttp"
	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

type Tracker struct {
	*nc.Watch
	client       *http.Client
	observations []nc.Observation
}

var _ tracker.Tracker = (*Tracker)(nil)

func New(productsFile string) (*Tracker, error) {
	t := &Tracker{client: boardhttp.New()}
	catalog, err := nc.ReadCatalog(productsFile)
	if err != nil {
		return nil, err
	}
	t.Watch = nc.NewWatch("NC Durham County ABC", catalog, len(stores), nc.MaxWatch, t.lookup)
	return t, nil
}

func (t *Tracker) Track() ([]tracker.InventoryItem, error) {
	return t.TrackContext(context.Background())
}

func (t *Tracker) TrackContext(ctx context.Context) ([]tracker.InventoryItem, error) {
	t.observations = nil
	rows, err := t.Watch.TrackContext(ctx)
	if err != nil {
		t.observations = nil
	}
	return rows, err
}

func (t *Tracker) lookup(ctx context.Context, product nc.Product) ([]tracker.InventoryItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/products/"+product.NCCode, nil)
	if err != nil {
		return nil, err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	rows, err := parseProduct(product, resp.StatusCode, resp.Body)
	if err != nil {
		return nil, err
	}
	// Keep explicit store zeros in history only. Public stock is positive-only.
	t.observations = append(t.observations, observe(product, resp.StatusCode, rows))
	return slices.DeleteFunc(rows, func(item tracker.InventoryItem) bool { return item.Quantity == 0 }), nil
}
