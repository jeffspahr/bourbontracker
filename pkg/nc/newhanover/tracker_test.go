package newhanover

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const search = `[{"Code":"27128","OnHand":51,"Stores":3,"Retail":23.9500,"ExcludeFromRetail":false}]`

const details = `[
	{"BoardId":"070","StoreId":"009","Code":"27128","Address1":"6715 Castle Hayne Rd.","State":"NC","ModifiedOn":"2026-10-25T02:01:55.477","OnHand":12},
	{"BoardId":"070","StoreId":"011","Code":"27128","Address1":"4840 Carolina Beach Road","State":"NC","ModifiedOn":"2026-10-25T02:01:55.477","OnHand":19},
	{"BoardId":"070","StoreId":"001","Code":"27128","Address1":"523 S. 17th St.","State":"NC","ModifiedOn":"2026-10-25T02:01:55.477","OnHand":20}
]`

func testTracker(t *testing.T, searchData, detailsData string) *Tracker {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "products.json")
	for name, data := range map[string]string{
		"products.json": `[
		{"nc_code":"27128","brand_name":"Woodford Reserve","listing_type":"Listed"},
		{"nc_code":"00026","brand_name":"Wyoming Whiskey","listing_type":"Listed"}
	]`,
		"00026.search.json":  "[]",
		"27128.search.json":  searchData,
		"27128.details.json": detailsData,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tr, err := New(path, dir)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestImport(t *testing.T) {
	tr := testTracker(t, search, details)
	if tr.StoreCount() != 9 || tr.ListingType("27128") != "Listed" || !slices.Equal(tr.ProductCodes(), []string{"00026", "27128"}) {
		t.Fatal("unexpected catalog metadata")
	}
	rows, err := tr.Track()
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	item := rows[0]
	if item.ProductID != "27128" || item.ProductName != "Woodford Reserve" || item.State != "NC" ||
		item.Board != "New Hanover" || item.County != "New Hanover" || item.PriceCents != 2395 || item.Quantity != 12 ||
		item.StoreID != "newhanover-store-009" || item.StoreAddress != "6015 Castle Hayne Rd., Castle Hayne, NC 28429" ||
		item.SourceDate != "2026-10-25" || item.Timestamp.IsZero() || item.Location.Latitude == 0 || item.Location.Longitude == 0 ||
		item.MixedUse {
		t.Fatalf("unexpected store inventory: %+v", rows)
	}
	if rows[1].StoreID != "newhanover-store-011" || !rows[1].MixedUse ||
		rows[2].StoreID != "newhanover-store-001" || !rows[2].MixedUse {
		t.Fatalf("shared locations must retain their IDs and require verification: %+v", rows[1:])
	}
}

func TestSkipUnnecessaryDetails(t *testing.T) {
	for _, data := range []string{"[]", strings.Replace(search, "false", "true", 1), `[{"Code":"27128","OnHand":0,"Stores":0,"Retail":23.9500,"ExcludeFromRetail":false}]`} {
		tr := testTracker(t, data, "invalid details")
		if rows, err := tr.Track(); err != nil || len(rows) != 0 {
			t.Fatal(err, rows)
		}
	}
}

func TestOptionalPrice(t *testing.T) {
	for raw, want := range map[string]int{"30.0000": 3000, "30": 3000, "23.9590": 0, "null": 0} {
		tr := testTracker(t, strings.Replace(search, "23.9500", raw, 1), details)
		rows, err := tr.Track()
		if err != nil || len(rows) != 3 || rows[0].PriceCents != want {
			t.Fatalf("price %s: rows=%v err=%v", raw, rows, err)
		}
	}
}

func TestRejectBadStock(t *testing.T) {
	for _, tc := range []struct{ name, search, details string }{
		{"null search", "null", details},
		{"different code", strings.Replace(search, "27128", "27127", 1), details},
		{"missing retail status", strings.Replace(search, "false", "null", 1), details},
		{"inconsistent zero", strings.Replace(search, "51", "0", 1), details},
		{"truncated search", search[:12], details},
		{"oversized response", search + strings.Repeat(" ", 128<<10), details},
		{"partial details", search, "[]"},
		{"unexpected trailing data", search, details + "[]"},
		{"wrong product", search, strings.Replace(details, "27128", "27127", 1)},
		{"wrong board", search, strings.Replace(details, "070", "071", 1)},
		{"unrecognized store at shared street", search, strings.Replace(details, `"001"`, `"003"`, 1)},
		{"retail audit ID at shared street", search, strings.Replace(details, `"001"`, `"101"`, 1)},
		{"permit-only audit ID at shared street", search, strings.Replace(details, `"001"`, `"103"`, 1)},
		{"dual-channel audit ID", search, strings.Replace(details, `"011"`, `"111"`, 1)},
		{"duplicate store", search, strings.NewReplacer("009", "001", "6715 Castle Hayne Rd.", "523 S. 17th St.").Replace(details)},
		{"relocated store", search, strings.Replace(details, "6715", "6815", 1)},
		{"wrong total", search, strings.Replace(details, "12}", "20}", 1)},
		{"missing quantity", search, strings.Replace(details, "12}", "null}", 1)},
		{"invalid date", search, strings.Replace(details, "2026-10", "2026-13", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := testTracker(t, tc.search, tc.details)
			if rows, err := tr.Track(); err == nil || rows != nil {
				t.Fatalf("unexpected inventory: %+v, %v", rows, err)
			}
		})
	}
}

func TestOfflineOnly(t *testing.T) {
	if _, err := New("", ""); err == nil {
		t.Fatal("accepted missing directory")
	}
	tr := testTracker(t, search, details)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := tr.TrackContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(tr.dir, "27128.details.json")); err != nil {
		t.Fatal(err)
	}
	if rows, err := tr.Track(); err == nil || len(rows) > 0 {
		t.Fatal("accepted incomplete import")
	}
}

func TestOrphanedDetailsCannotClearInventory(t *testing.T) {
	tr := testTracker(t, search, details)
	if err := os.Remove(filepath.Join(tr.dir, "27128.search.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := New(filepath.Join(tr.dir, "products.json"), tr.dir); err == nil {
		t.Fatal("accepted details without their matching search")
	}
}
