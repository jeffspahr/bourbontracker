package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
)

// The last two headings are reversed to catch positional column assumptions.
const header = "observed_at,NC Code,Description,Bottle Size (L),Retail Price,Wendover Ave,Fairfield Rd,Parris Ave,Gate City Blvd,English Rd,Brookridge Lane,Skeet Club Rd\n"
const example = "2026-01-09T21:00:00-05:00,00042,Example,0.750,$49.95,0,2,0,1,0,3,6\n"

var (
	now     = time.Date(2026, time.January, 15, 12, 0, 0, 0, time.UTC)
	catalog = map[string]nc.Product{"00042": {NCCode: "00042", BrandName: "Example", Size: ".75L", ListingType: "Listed"}}
)

func TestReport(t *testing.T) {
	const unknown = "2026-01-10T02:00:00Z,00073,Example,1.000,$59.95,0,0,0,0,0,0,0\n"
	rows, err := read(strings.NewReader("\ufeff"+header+example+unknown), catalog, now)
	if err != nil || len(rows) != 2 {
		t.Fatal(err, rows)
	}
	r := rows[0]
	if r.Source != source || r.SalesChannel != "unspecified" || !r.CatalogMatched || r.Listing != "Listed" ||
		r.PriceCents != 4995 || r.Status != "stocked" || r.ProductID != "00042" || r.ProductName != "Example 750 ml" ||
		r.Board != "High Point" || r.ObservedAt.Format(time.RFC3339) != "2026-01-10T02:00:00Z" {
		t.Fatalf("wrong observation: %+v", r)
	}
	want := []int{0, 2, 0, 1, 0, 6, 3}
	if len(r.Stores) != len(want) {
		t.Fatal(r.Stores)
	}
	for i, number := range []string{"1", "2", "3", "5", "6", "7", "8"} {
		if r.Stores[i].ID != "highpoint-store-"+number || r.Stores[i].Quantity != want[i] {
			t.Fatalf("bad mapping: %+v", r.Stores)
		}
	}
	r = rows[1]
	if r.CatalogMatched || r.Listing != "" || r.ProductID != "00073" || r.ProductName != "Example 1 L" ||
		r.Status != "out_of_stock" || len(r.Stores) != 7 {
		t.Fatal("wrong handling of unmatched all-zero row", r)
	}
}

func TestInvalidReport(t *testing.T) {
	for _, pair := range [][2]string{
		{"Gate City Blvd", "English Rd"}, {"Parris Ave,", ""}, {"Wendover Ave", "Unknown Rd"},
		{",0,2,", ",,2,"}, {",0,2,", ",-1,2,"}, {",0,2,", ",0.1,2,"}, {",3,6", ",3"},
		{"00042", "42"}, {"Example", "Something else"}, {"0.750", "1.000"}, {"0.750", "NaN"},
		{"0.750", "0.000"}, {"$49.95", "$49.995"}, {"-05:00", ""}, {"2026-", "2028-"}, {example, ""},
	} {
		input := strings.Replace(header+example, pair[0], pair[1], 1)
		if _, err := read(strings.NewReader(input), catalog, now); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestReplay(t *testing.T) {
	dir := t.TempDir()
	write := func(name, row string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(header+row), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := write("first.csv", example)
	second := write("second.csv", strings.Replace(example, "09T", "10T", 1))
	incorrect := write("invalid.csv", strings.Replace(example, ",0,2,", ",,2,", 1))
	save := func(files ...string) error { return convert(files, dir, catalog, now) }
	load := func() []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, "high-point-history.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if err := save(first); err != nil {
		t.Fatal(err)
	}
	initial := load()
	if err := save(second, first); err != nil {
		t.Fatal(err)
	}
	data := load()
	if !bytes.HasPrefix(data, initial) || bytes.Count(data, []byte("\n")) != 2 {
		t.Fatal("earlier observations changed")
	}
	if err := save(first, second); err != nil || !bytes.Equal(data, load()) {
		t.Fatal("replay changed observations", err)
	}
	for _, files := range [][]string{{first, second, incorrect}, {first, second, first}, {second}, {first}} {
		if err := save(files...); err == nil || !bytes.Equal(data, load()) {
			t.Errorf("unsafe history update from %v", files)
		}
	}
}

func TestUnknownCodeStillRequiresConsistentIdentity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "observations.csv")
	save := func(rows string) error {
		t.Helper()
		if err := os.WriteFile(path, []byte(header+rows), 0600); err != nil {
			t.Fatal(err)
		}
		return convert([]string{path}, dir, nil, now)
	}
	if err := save(example); err != nil {
		t.Fatal(err)
	}
	history := filepath.Join(dir, "high-point-history.jsonl")
	before, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}
	later := strings.Replace(example, "09T", "10T", 1)
	for _, change := range [][2]string{{"Example", "Another"}, {"0.750", "0.375"}} {
		if err := save(example + strings.Replace(later, change[0], change[1], 1)); err == nil {
			t.Errorf("joined two products on a missing catalog code: %q", change[1])
		}
		if data, err := os.ReadFile(history); err != nil || !bytes.Equal(before, data) {
			t.Fatalf("existing observations changed: %v", err)
		}
	}
	if err := save(example + later); err != nil {
		t.Fatal(err)
	}
}
