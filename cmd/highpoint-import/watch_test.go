package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

const (
	watchHeader = "observed_at,NC Code,Description,Bottle Size (L),Retail Price,Wendover Ave,Fairfield Rd,Parris Ave,Gate City Blvd,English Rd,Brookridge Lane,Skeet Club Rd,result\n"
	checked     = "2026-01-10T02:00:00Z"
	later       = "2026-01-11T02:00:00Z"
	positive    = ",Example,0.750,$49.95,0,2,0,1,0,3,6,reported\n"
	zeros       = ",Example,0.750,$49.95,0,0,0,0,0,0,0,reported\n"
	miss        = ",,,,,,,,,,,no_match\n"
)

type fixture struct {
	t        *testing.T
	dir      string
	products map[string]nc.Product
	seed     string
}

func (f fixture) write(name, data string) string {
	f.t.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f fixture) read(name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, name))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func (f fixture) run(csv string) error {
	var path string
	if csv != "" {
		path = f.write("new.csv", csv)
	}
	return updateWatch(filepath.Join(f.dir, "watch.txt"), path, f.dir, f.products, now)
}

func (f fixture) output() [3]string {
	return [3]string{f.read("high-point-history.jsonl"), f.read("highpoint-watch.json"), f.read("inventory-highpoint.json")}
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	f := fixture{t: t, dir: t.TempDir(), products: make(map[string]nc.Product), seed: watchHeader}
	var codes []string
	for i := 1; i <= 15; i++ {
		code := fmt.Sprintf("%05d", i)
		codes = append(codes, code)
		f.products[code] = nc.Product{NCCode: code, BrandName: "Example", ListingType: "Listed", Size: ".75L"}
		result := miss
		switch i {
		case 1:
			result = positive
		case 2:
			result = zeros
		case 3:
			result = strings.Replace(miss, "no_match", "description_miss", 1)
		}
		f.seed += checked + "," + code + result
	}
	// Launch includes an older check. The latest result must win regardless
	// of CSV order or the order in which codes appear in the watch file.
	f.seed += "2026-01-09T00:00:00Z,00002" + positive
	slices.Reverse(codes)
	f.write("watch.txt", strings.Join(codes, ",")+"\n")
	return f
}

func TestWatchReports(t *testing.T) {
	f := newFixture(t)
	if err := f.run(f.seed); err != nil {
		t.Fatal(err)
	}
	out := f.output()
	lines := strings.Split(strings.TrimSuffix(out[0], "\n"), "\n")
	if len(lines) != 16 {
		t.Fatalf("got %d events", len(lines))
	}
	var event reading
	if err := json.Unmarshal([]byte(lines[2]), &event); err != nil || event.Status != "out_of_stock" || len(event.Stores) != 7 {
		t.Fatal("lost explicit zeros", event, err)
	}
	for i, method := range []string{"description", "code"} {
		line := lines[i+3]
		if !strings.Contains(line, `"searchMethod":"`+method+`"`) || strings.Contains(line, `"priceCents"`) || strings.Contains(line, `"stores"`) {
			t.Fatalf("bad search metadata %s", line)
		}
	}
	var watch []watchEntry
	if err := json.Unmarshal([]byte(out[1]), &watch); err != nil || len(watch) != 15 {
		t.Fatal("bad watch", watch, err)
	}
	for i, r := range watch {
		expected := "no_exact_match"
		if i == 0 {
			expected = "stocked"
		} else if i == 1 {
			expected = "out_of_stock"
		}
		if r.ProductID != fmt.Sprintf("%05d", i+1) || r.Status != expected || r.ProductName != "Example 750 ml" || r.ObservedAt.Format("2006-01-02T15:04:05Z07:00") != checked {
			t.Fatal("unexpected watch row", r)
		}
	}
	var inventory []tracker.InventoryItem
	if err := json.Unmarshal([]byte(out[2]), &inventory); err != nil || len(inventory) != 4 {
		t.Fatal("bad inventory", inventory, err)
	}
	for i, r := range inventory {
		if r.Quantity != []int{2, 1, 6, 3}[i] || r.StoreID != "highpoint-store-"+[]string{"2", "5", "7", "8"}[i] ||
			r.ProductID != "00001" || r.ProductName != "Example 750 ml" || r.ListingType != "Listed" ||
			r.PriceCents != 4995 || r.State != "NC" || r.Board != "High Point" || r.County != "Guilford" ||
			r.MixedUse || r.SourceDate != "" || r.StoreURL != source || r.Timestamp != watch[0].ObservedAt {
			t.Fatalf("wrong map row %+v", r)
		}
	}
	if r := inventory[1]; r.StoreAddress != "6023-A West Gate City Blvd, Greensboro, NC" || r.Location.Latitude != 36.001740 || r.Location.Longitude != -79.905352 {
		t.Fatalf("bad address/pin %+v", r)
	}

	// The saved report can be reproduced without the current catalog.
	products := f.products
	f.products = nil
	f.write("inventory-highpoint.json", "incomplete")
	if err := f.run(""); err != nil || f.output() != out {
		t.Fatal("rebuild failed", err)
	}
	f.products = products
	p := products["00001"]
	p.ListingType = "Limited"
	products["00001"] = p
	if err := f.run(f.seed); err != nil || f.output() != out {
		t.Fatal("replay changed history", err)
	}
	fresh := watchHeader + later + ",00001" + miss
	if err := f.run(fresh); err != nil {
		t.Fatal(err)
	}
	after := f.output()
	if !strings.HasPrefix(after[0], out[0]) || strings.Count(after[0], "\n") != 17 ||
		!strings.Contains(after[0], `"listing":"Limited"`) || after[2] != "[]" {
		t.Fatal("failed to append the search or clear old positives")
	}
	if err := f.run(fresh); err != nil || after != f.output() {
		t.Fatal("replayed update changed state", err)
	}
}

func TestWatchRejectsInvalidCapture(t *testing.T) {
	f := newFixture(t)
	if err := f.run(watchHeader + checked + ",00001" + positive); err == nil {
		t.Fatal("incomplete bootstrap accepted")
	}
	if err := f.run(f.seed); err != nil {
		t.Fatal(err)
	}
	out := f.output()
	row := later + ",00001"
	for _, bad := range []string{
		header + example, watchHeader, watchHeader + row + miss + row + miss,
		watchHeader + row + strings.Replace(miss, "no_match", "unknown", 1),
		watchHeader + row + strings.Replace(miss, ",,", ",0,", 1),
		watchHeader + row + strings.Replace(miss, ",no_match", "0,no_match", 1),
		watchHeader + row + strings.Replace(positive, "Example", "Other", 1),
		watchHeader + row + strings.Replace(positive, "0.750", "1.000", 1),
		watchHeader + row + strings.Replace(positive, ",0,2,", ",0,,", 1),
		watchHeader + "2026-01-09T01:00:00Z,00001" + positive,
		watchHeader + checked + ",00001" + zeros,
		watchHeader + later + ",99999" + miss,
	} {
		if err := f.run(bad); err == nil || f.output() != out {
			t.Errorf("unsafe update %q: %v", bad, err)
		}
	}
	p := f.products["00001"]
	p.BrandName = "Renamed"
	f.products["00001"] = p
	if err := f.run(watchHeader + row + miss); err == nil || f.output() != out {
		t.Fatal("accepted identity change", err)
	}
	codes := f.read("watch.txt")
	for _, bad := range []string{codes + ",00017", codes[6:], strings.Replace(codes, "00001", "00002", 1), strings.Replace(codes, "00001", "1", 1)} {
		f.write("watch.txt", bad)
		if err := f.run(""); err == nil || f.output() != out {
			t.Fatal("bad watchlist accepted", bad, err)
		}
	}
}

func TestWatchRejectsCorruptHistory(t *testing.T) {
	f := newFixture(t)
	if err := f.run(f.seed); err != nil {
		t.Fatal(err)
	}
	out := f.output()
	lines := strings.SplitAfter(out[0], "\n")
	for _, bad := range []string{
		"", out[0][:len(out[0])-1], out[0] + lines[1], out[0] + lines[0], strings.Join(lines[:15], ""),
		strings.Replace(out[0], `"quantity":0`, `"quantity":null`, 1),
		strings.Replace(out[0], `,"quantity":0`, "", 1),
		strings.Replace(out[0], `"quantity":2`, `"quantity":-2`, 1),
		strings.Replace(out[0], "highpoint-store-1", "highpoint-store-4", 1),
		strings.Replace(out[0], "highpoint-store-1", "highpoint-store-2", 1),
		strings.Replace(out[0], "stocked", "out_of_stock", 1),
		strings.Replace(out[0], "Example", "Other", 1),
		strings.Replace(out[0], "00001", "99999", 1),
		strings.Replace(out[0], "2026-01-09", "2030-01-09", 1),
		strings.Replace(out[0], "High Point", "Another board", 1),
		strings.Replace(out[0], `"searchMethod":"description"`, `"searchMethod":"unknown"`, 1),
	} {
		f.write("high-point-history.jsonl", bad)
		if err := f.run(""); err == nil || f.output() != [3]string{bad, out[1], out[2]} {
			t.Fatal("bad history accepted or changed", err)
		}
	}
}
