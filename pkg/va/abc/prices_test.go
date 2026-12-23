package abc

import (
	"net/http"
	"testing"
	"time"
)

func TestCatalogPrices(t *testing.T) {
	var tr Tracker
	if err := tr.loadProducts("../../../products.json"); err != nil {
		t.Fatal(err)
	}
	for code, price := range catalogPrices {
		month, err := time.Parse("2006-01", price.month)
		if err != nil || price.cents <= 0 || tr.products[code] == "" {
			t.Fatalf("invalid price for %q: %+v", code, price)
		}
		if priceFor(code, month) != price || priceFor(code, month.AddDate(0, 3, -1)) != price {
			t.Errorf("%s missing in its price window", code)
		}
		if priceFor(code, month.AddDate(0, 3, 0)) != (catalogPrice{}) || priceFor(code, month.AddDate(0, 0, -1)) != (catalogPrice{}) {
			t.Errorf("out-of-date price returned for %s", code)
		}
	}
}

func TestBottleSizesKeepSeparatePrices(t *testing.T) {
	previous := catalogPrices
	t.Cleanup(func() { catalogPrices = previous })
	month := time.Now().UTC().Format("2006-01")
	catalogPrices = map[string]catalogPrice{"016850": {8299, month}}
	tr := testTracker([]string{"32"})
	tr.products = map[string]string{"016850": "Blantons", "016845": "Blantons 375ml"}
	stubHTTP(t, func(r *http.Request) (*http.Response, error) {
		return response(200, `{"products":[
			{"productId":"016850","storeInfo":{"quantity":1,"storeId":32}},
			{"productId":"016845","storeInfo":{"quantity":3,"storeId":32}}
		]}`), nil
	})
	items, err := tr.Track()
	if err != nil || len(items) != 2 {
		t.Fatalf("expected both bottles, got %v, err=%v", items, err)
	}
	if items[0].PriceCents != 8299 || items[0].PriceMonth != month ||
		items[1].PriceCents != 0 || items[1].PriceMonth != "" {
		t.Fatalf("incorrect prices for distinct bottle sizes: %+v", items)
	}
}
