package newhanover

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// Retail locations and map pins from https://www.newhanovercountyabc.com/locations-hours/
// and https://abc2.nc.gov/Districts/Board/135. Store 011 uses the US Census
// Geocoder. Match the stable ID and street, never the map's changing letters.
// The API gives Wilmington for every city and misprints 6015 as 6715 for 009.
var stores = map[string]struct {
	street   string
	cityZip  string
	location tracker.Location
}{
	"001": {"523 S. 17th St.", "Wilmington, NC 28401", tracker.Location{Latitude: 34.2299099, Longitude: -77.926328}},
	"002": {"2378 Carolina Beach Rd.", "Wilmington, NC 28401", tracker.Location{Latitude: 34.1961026, Longitude: -77.9369939}},
	"004": {"6990 Wrightsville Ave.", "Wilmington, NC 28403", tracker.Location{Latitude: 34.2196834, Longitude: -77.8232185}},
	"005": {"1020 N. Lake Park Blvd.", "Carolina Beach, NC 28428", tracker.Location{Latitude: 34.0436286, Longitude: -77.8970313}},
	"006": {"3544 S. College Rd.", "Wilmington, NC 28412", tracker.Location{Latitude: 34.1773901, Longitude: -77.8916999}},
	"008": {"5410 Market St.", "Wilmington, NC 28405", tracker.Location{Latitude: 34.2457608, Longitude: -77.868672}},
	"009": {"6015 Castle Hayne Rd.", "Castle Hayne, NC 28429", tracker.Location{Latitude: 34.3575292, Longitude: -77.9000951}},
	"010": {"8122 Market St", "Wilmington, NC 28411", tracker.Location{Latitude: 34.2957599, Longitude: -77.7933757}},
	"011": {"4840 Carolina Beach Road", "Wilmington, NC 28412", tracker.Location{Latitude: 34.1531714, Longitude: -77.9064923}},
}

type searchResult struct {
	Code              string
	OnHand            *int32
	Stores            *int32
	ExcludeFromRetail *bool
	Retail            json.RawMessage
}

type storeResult struct {
	BoardID, StoreID      string
	Code, Address1, State string
	OnHand                *int32
	ModifiedOn            string
}

func (t *Tracker) lookup(ctx context.Context, product nc.Product) ([]tracker.InventoryItem, error) {
	var matches []searchResult
	if err := t.read(ctx, product.NCCode, "search", &matches); err != nil {
		return nil, err
	}
	// The widget uses [] for a valid no-match. Null, a different PLU, or
	// multiple matches cannot safely clear a cached result.
	if matches != nil && len(matches) == 0 {
		return nil, nil
	}
	if len(matches) != 1 || matches[0].Code != product.NCCode {
		return nil, fmt.Errorf("missing or ambiguous product match")
	}
	m := matches[0]
	if m.ExcludeFromRetail == nil || m.OnHand == nil || m.Stores == nil ||
		*m.OnHand < 0 || *m.Stores < 0 || int(*m.Stores) > len(stores) || (*m.OnHand == 0) != (*m.Stores == 0) {
		return nil, fmt.Errorf("invalid product totals or retail status")
	}
	if *m.ExcludeFromRetail || *m.OnHand == 0 {
		return nil, nil
	}
	var rows []storeResult
	if err := t.read(ctx, product.NCCode, "details", &rows); err != nil {
		return nil, err
	}
	if len(rows) != int(*m.Stores) {
		return nil, fmt.Errorf("store count disagrees with product total")
	}
	// The board uses four decimal places (e.g. 23.9500). Strip insignificant
	// zeros only and let ParsePriceCents reject ambiguous or sub-cent prices.
	price := string(m.Retail)
	if strings.Contains(price, ".") {
		price = strings.TrimSuffix(strings.TrimRight(price, "0"), ".")
	}
	base := tracker.InventoryItem{
		Timestamp:   time.Now(),
		ProductID:   product.NCCode,
		ProductName: tracker.NormalizeProductName(product.BrandName),
		ListingType: product.ListingType,
		PriceCents:  tracker.ParsePriceCents(price),
		State:       "NC",
		Board:       "New Hanover",
		County:      "New Hanover",
		StoreURL:    baseURL,
	}
	seen := make(map[string]bool)
	var items []tracker.InventoryItem
	var total int64
	for _, row := range rows {
		id := row.StoreID
		info, ok := stores[id]
		street := strings.TrimSpace(row.Address1)
		if id == "009" && street == "6715 Castle Hayne Rd." {
			street = "6015 Castle Hayne Rd."
		}
		if !ok || seen[id] || row.Code != product.NCCode || row.BoardID != "070" ||
			row.State != "NC" || street != info.street || row.OnHand == nil || *row.OnHand <= 0 {
			return nil, fmt.Errorf("invalid, relocated or duplicate store %q", id)
		}
		seen[id] = true
		modified, err := time.Parse("2006-01-02T15:04:05", row.ModifiedOn)
		if err != nil {
			return nil, fmt.Errorf("invalid source date at store %s", id)
		}
		item := base
		// ModifiedOn has no documented timezone or guarantee of shelf freshness.
		item.SourceDate = modified.Format(time.DateOnly)
		item.StoreID = "newhanover-store-" + id
		item.StoreAddress = info.street + ", " + info.cityZip
		item.Location = info.location
		item.Quantity = int(*row.OnHand)
		// 17th & Castle and Monkey Junction also house permit-only counters.
		// The public results don't break down stock by customer type.
		item.MixedUse = id == "001" || id == "011"
		items = append(items, item)
		total += int64(*row.OnHand)
	}
	if total != int64(*m.OnHand) {
		return nil, fmt.Errorf("store quantities disagree with product total")
	}
	return items, nil
}
