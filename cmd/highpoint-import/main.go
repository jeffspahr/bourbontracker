// Command highpoint-import converts saved High Point report rows into dated
// history. Watch mode can rebuild publication files from that history alone.
// Neither mode contacts an inventory provider.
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
var stores = []struct {
	heading, id, address string
	lat, lon             float64
}{
	{"Wendover Ave", "highpoint-store-1", "4835 W. Wendover Ave, Suite 147, Jamestown, NC", 36.044088, -79.925145},
	{"Fairfield Rd", "highpoint-store-2", "201 W. Fairfield Rd, High Point, NC", 35.923241, -79.985715},
	{"Parris Ave", "highpoint-store-3", "242 E. Parris Ave, High Point, NC", 35.985723, -80.018141},
	{"Gate City Blvd", "highpoint-store-5", "6023-A West Gate City Blvd, Greensboro, NC", 36.001740, -79.905352},
	{"English Rd", "highpoint-store-6", "2806 English Rd, High Point, NC", 35.930594, -80.041262},
	{"Skeet Club Rd", "highpoint-store-7", "1583 Skeet Club Rd, High Point, NC", 36.032559, -79.970480},
	{"Brookridge Lane", "highpoint-store-8", "3318 Brookridge Lane, High Point, NC", 36.004534, -80.036980},
}

type reading struct {
	nc.Observation
	Source         string `json:"source"`
	SalesChannel   string `json:"salesChannel"`
	CatalogMatched bool   `json:"catalogMatched"`
	SearchMethod   string `json:"searchMethod,omitempty"`
}

func main() {
	catalog := flag.String("nc-products", "nc-products.json", "Path to the NC catalog")
	dir := flag.String("out-dir", "", "Existing directory for high-point-history.jsonl")
	watch := flag.String("watch-file", "", "Path to the shared 15-code NC watchlist. Omit the new CSV to rebuild saved results.")
	flag.Parse()
	if *dir == "" || (*watch == "" && flag.NArg() == 0) || (*watch != "" && flag.NArg() > 1) {
		log.Fatal("usage: highpoint-import -out-dir DIR [-nc-products FILE] {-watch-file FILE [NEW.csv] | CAPTURE.csv ...}")
	}
	var products map[string]nc.Product
	var err error
	if flag.NArg() > 0 {
		products, err = nc.ReadCatalog(*catalog)
		if err != nil {
			log.Fatal(err)
		}
	}
	if *watch != "" {
		err = updateWatch(*watch, flag.Arg(0), *dir, products, time.Now())
	} else {
		err = convert(flag.Args(), *dir, products, time.Now())
	}
	if err != nil {
		log.Fatal(err)
	}
}

func compareReadings(a, b reading) int {
	if d := a.ObservedAt.Compare(b.ObservedAt); d != 0 {
		return d
	}
	return strings.Compare(a.ProductID, b.ProductID)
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
	slices.SortFunc(rows, compareReadings)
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
	return readCSV(input, products, now, false)
}

func readCSV(input io.Reader, products map[string]nc.Product, now time.Time, watch bool) ([]reading, error) {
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
	if watch {
		if header[len(header)-1] != "result" {
			return nil, fmt.Errorf("watch capture requires a final result column")
		}
		expected = append(expected, "result")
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
		result := "reported"
		if watch {
			if product, ok := products[get("NC Code")]; !ok || strings.TrimSpace(product.Size) == "" {
				return nil, fmt.Errorf("row %d: missing catalog product or size for %q", line, get("NC Code"))
			}
			result = get("result")
			if result != "reported" {
				for _, name := range expected[2 : len(expected)-1] {
					if fields[columns[name]] != "" {
						return nil, fmt.Errorf("row %d: unexpected value for %s without a reported row", line, name)
					}
				}
			}
		}
		row, err := parse(get, result, products, now)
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

func parse(get func(string) string, result string, products map[string]nc.Product, now time.Time) (reading, error) {
	when, err := time.Parse(time.RFC3339, get("observed_at"))
	if err != nil || when.IsZero() || when.After(now) {
		return reading{}, fmt.Errorf("invalid or future observation time")
	}
	code, name, size := get("NC Code"), get("Description"), get("Bottle Size (L)")
	if !codePattern.MatchString(code) {
		return reading{}, fmt.Errorf("invalid NC code")
	}
	entry, matched := products[code]
	r := reading{
		Observation: nc.Observation{
			Board: "High Point", ObservedAt: when.UTC(), ProductID: code,
			Listing: entry.ListingType,
		},
		Source: source, SalesChannel: "unspecified", CatalogMatched: matched,
	}
	switch result {
	case "no_match", "description_miss":
		r.ProductName = entry.DisplayName()
		r.Status = "no_exact_match"
		r.SearchMethod = "code"
		if result == "description_miss" {
			r.SearchMethod = "description"
		}
		return r, nil
	case "reported":
		r.Status = "out_of_stock"
	default:
		return reading{}, fmt.Errorf("unknown capture result %q", result)
	}
	r.PriceCents = tracker.ParsePriceCents(get("Retail Price"))
	if name == "" || r.PriceCents == 0 || !sizePattern.MatchString(size) || size == "0.000" {
		return reading{}, fmt.Errorf("invalid product, bottle size or price")
	}
	product := nc.Product{NCCode: code, BrandName: name, Size: size + "L"}
	r.ProductName = product.DisplayName()
	if matched && !strings.EqualFold(r.ProductName, entry.DisplayName()) {
		return reading{}, fmt.Errorf("description or size disagrees with catalog for %s", code)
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
