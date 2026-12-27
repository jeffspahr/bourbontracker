// Command highpoint-import converts saved High Point stock report rows into
// dated local history. The CSV files are the source of truth. No polling.
package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

const source = "https://highpointabc.com/pages/view-inventory"

// The report uses street labels, not consecutive store numbers. The missing
// #4 is intentional. See docs/nc-boards.md for the directory and crosswalk.
var stores = []struct{ heading, id string }{
	{"Wendover Ave", "highpoint-store-1"},
	{"Fairfield Rd", "highpoint-store-2"},
	{"Parris Ave", "highpoint-store-3"},
	{"Gate City Blvd", "highpoint-store-5"},
	{"English Rd", "highpoint-store-6"},
	{"Skeet Club Rd", "highpoint-store-7"},
	{"Brookridge Lane", "highpoint-store-8"},
}

type reading struct {
	nc.Observation
	Source         string `json:"source"`
	SalesChannel   string `json:"salesChannel"`
	CatalogMatched bool   `json:"catalogMatched"`
}

func main() {
	catalog := flag.String("nc-products", "nc-products.json", "Path to the NC catalog")
	dir := flag.String("out-dir", "", "Existing directory for high-point-history.jsonl")
	flag.Parse()
	if *dir == "" || flag.NArg() == 0 {
		log.Fatal("usage: highpoint-import -out-dir DIR [-nc-products FILE] CAPTURE.csv ...")
	}
	products, err := nc.ReadCatalog(*catalog)
	if err != nil {
		log.Fatal(err)
	}
	if err := convert(flag.Args(), *dir, products, time.Now()); err != nil {
		log.Fatal(err)
	}
}

func convert(files []string, dir string, products map[string]nc.Product, now time.Time) error {
	var rows []reading
	for _, path := range files {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		part, err := read(file, products, now)
		file.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		rows = append(rows, part...)
	}
	slices.SortFunc(rows, func(a, b reading) int {
		if d := a.ObservedAt.Compare(b.ObservedAt); d != 0 {
			return d
		}
		return strings.Compare(a.ProductID, b.ProductID)
	})
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	// Even codes missing from the catalog need a stable identity across captures.
	names := make(map[string]string)
	for i, row := range rows {
		if name, ok := names[row.ProductID]; ok && !strings.EqualFold(name, row.ProductName) {
			return fmt.Errorf("inconsistent description or size for %s", row.ProductID)
		}
		names[row.ProductID] = row.ProductName
		if i > 0 && rows[i-1].ObservedAt.Equal(row.ObservedAt) && rows[i-1].ProductID == row.ProductID {
			return fmt.Errorf("duplicate observation of %s at %s", row.ProductID, row.ObservedAt)
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	// A partial new capture must not silently replace older observations.
	path := filepath.Join(dir, "high-point-history.jsonl")
	previous, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(previous) > 0 && (previous[len(previous)-1] != '\n' || !bytes.HasPrefix(data.Bytes(), previous)) {
		return fmt.Errorf("existing history differs, supply all prior captures or use a new directory")
	}
	if bytes.Equal(previous, data.Bytes()) {
		return nil
	}
	return tracker.WriteSnapshot(path, data.Bytes())
}

var (
	codePattern = regexp.MustCompile(`^[0-9]{5}$`)
	sizePattern = regexp.MustCompile(`^(0|[1-9][0-9]?)\.[0-9]{3}$`)
)

func read(input io.Reader, products map[string]nc.Product, now time.Time) ([]reading, error) {
	reader := csv.NewReader(input)
	header, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("missing report header: %w", err)
	}
	header[0] = strings.TrimPrefix(header[0], "\ufeff")
	expected := []string{"observed_at", "NC Code", "Description", "Bottle Size (L)", "Retail Price"}
	for _, store := range stores {
		expected = append(expected, store.heading)
	}
	columns := make(map[string]int)
	for i, name := range header {
		columns[name] = i
	}
	if len(header) != len(expected) {
		return nil, fmt.Errorf("expected %d columns, got %d", len(expected), len(header))
	}
	for _, name := range expected {
		if _, ok := columns[name]; !ok {
			return nil, fmt.Errorf("missing column %q", name)
		}
	}

	var rows []reading
	for {
		fields, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		line, _ := reader.FieldPos(0)
		get := func(key string) string { return strings.TrimSpace(fields[columns[key]]) }
		row, err := parse(get, products, now)
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", line, err)
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("empty stock report")
	}
	return rows, nil
}

func parse(get func(string) string, products map[string]nc.Product, now time.Time) (reading, error) {
	when, err := time.Parse(time.RFC3339, get("observed_at"))
	if err != nil || when.IsZero() || when.After(now) {
		return reading{}, fmt.Errorf("invalid or future observation time")
	}
	code, name, size := get("NC Code"), get("Description"), get("Bottle Size (L)")
	price := tracker.ParsePriceCents(get("Retail Price"))
	if !codePattern.MatchString(code) || name == "" || price == 0 ||
		!sizePattern.MatchString(size) || size == "0.000" {
		return reading{}, fmt.Errorf("invalid product, bottle size or price")
	}

	product := nc.Product{NCCode: code, BrandName: name, Size: size + "L"}
	entry, matched := products[code]
	if matched && !strings.EqualFold(product.DisplayName(), entry.DisplayName()) {
		return reading{}, fmt.Errorf("description or size disagrees with catalog for %s", code)
	}
	// Keep absent codes as report evidence, without assigning a listing or
	// interpreting them as another product of the same brand.
	r := reading{
		Observation: nc.Observation{
			Board: "High Point", ObservedAt: when.UTC(), ProductID: code,
			ProductName: product.DisplayName(), Listing: entry.ListingType,
			PriceCents: price, Status: "out_of_stock",
		},
		Source: source, SalesChannel: "unspecified", CatalogMatched: matched,
	}
	for _, store := range stores {
		n, err := strconv.ParseUint(get(store.heading), 10, 31)
		if err != nil {
			return reading{}, fmt.Errorf("invalid or missing count for %s", store.heading)
		}
		if n > 0 {
			r.Status = "stocked"
		}
		r.Stores = append(r.Stores, nc.StoreCount{ID: store.id, Quantity: int(n)})
	}
	return r, nil
}
