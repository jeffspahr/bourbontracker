package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/jeffspahr/bourbontracker/pkg/boardhttp"
	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

var (
	ncCodePattern = regexp.MustCompile(`^[0-9]{5}$`)
	casesPattern  = regexp.MustCompile(`^([0-9]+|[0-9]{1,3}(,[0-9]{3})+)$`)
	outputFile    = flag.String("output", "nc-products.json", "Output JSON file")
	listingType   = flag.String("listing", "", "Filter by listing type (Limited, Allocation, Listed, Barrel, Christmas)")
	minCases      = flag.Int("min-cases", 0, "Minimum cases available to include")
)

func main() {
	flag.Parse()

	fmt.Fprintf(os.Stderr, "Fetching NC ABC warehouse stock data...\n")

	state, statePath, err := tracker.LoadChecks(*outputFile)
	if err != nil {
		log.Fatal(err)
	}
	if pause := state["warehouse"].Stop; pause.Active() {
		log.Fatal(pause)
	}
	client := boardhttp.New()
	resp, err := client.Get("https://abc2.nc.gov/StoresBoards/Stocks")
	if err != nil {
		if saveErr := state.SaveStop(statePath, "warehouse", err); saveErr != nil {
			log.Printf("Failed to save warehouse stop: %v", saveErr)
		}
		log.Fatalf("Failed to fetch stock page: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Fatalf("Unexpected status code: %d", resp.StatusCode)
	}

	const maxReport = 32 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReport+1))
	if len(body) > maxReport {
		log.Fatal("Oversized warehouse report")
	}
	if err != nil {
		log.Fatalf("Failed to read response: %v", err)
	}

	products, err := parseStockPage(string(body))
	if err != nil {
		log.Fatalf("Failed to parse stock page: %v", err)
	}

	// Apply filters
	filtered := filterProducts(products)

	fmt.Fprintf(os.Stderr, "Found %d products (filtered from %d total)\n", len(filtered), len(products))

	// Write to JSON
	data, err := json.MarshalIndent(filtered, "", "  ")
	if err != nil {
		log.Fatalf("Failed to marshal JSON: %v", err)
	}

	if err := tracker.WriteSnapshot(*outputFile, data); err != nil {
		log.Fatalf("Failed to write output file: %v", err)
	}

	fmt.Fprintf(os.Stderr, "Wrote %d products to %s\n", len(filtered), *outputFile)

	// Print summary by listing type
	typeCount := make(map[string]int)
	for _, p := range filtered {
		typeCount[p.ListingType]++
	}

	fmt.Fprintf(os.Stderr, "\nBreakdown by Listing Type:\n")
	for listType, count := range typeCount {
		fmt.Fprintf(os.Stderr, "  %s: %d\n", listType, count)
	}
}

func parseStockPage(html string) ([]nc.Product, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML: %w", err)
	}

	// The mobile summary repeats the codes but omits listing types. Require
	// exactly one detailed table and reject shifted columns or partial rows.
	headings := []string{"NC Code", "Brand Name", "Listing Type", "Total Available", "Size", "Cases Per Pallet", "Supplier"}
	table := doc.Find("table").FilterFunction(func(_ int, table *goquery.Selection) bool {
		headers := table.Find("thead th")
		for i, heading := range headings {
			if strings.TrimSpace(headers.Eq(i).Text()) != heading {
				return false
			}
		}
		return true
	})
	if table.Length() != 1 {
		return nil, fmt.Errorf("expected one detailed stock table, found %d", table.Length())
	}

	var products []nc.Product
	seen := make(map[string]bool)
	width := table.Find("thead th").Length()
	for i, row := range table.Find("tbody tr").EachIter() {
		cols := row.Find("td")
		if cols.Length() != width {
			return nil, fmt.Errorf("unexpected columns in stock row %d", i+1)
		}
		cell := func(index int) string { return strings.TrimSpace(cols.Eq(index).Text()) }
		code, name, listing := cell(0), cell(1), cell(2)
		if !ncCodePattern.MatchString(code) || seen[code] || name == "" {
			return nil, fmt.Errorf("invalid or duplicate product in stock row %d", i+1)
		}
		if !slices.Contains([]string{"Limited", "Allocation", "Listed", "Barrel", "Christmas"}, listing) {
			return nil, fmt.Errorf("unknown listing type in stock row %d", i+1)
		}
		cases := cell(3)
		available, err := strconv.Atoi(strings.ReplaceAll(cases, ",", ""))
		if err != nil || !casesPattern.MatchString(cases) {
			return nil, fmt.Errorf("invalid availability in stock row %d", i+1)
		}
		seen[code] = true
		products = append(products, nc.Product{
			NCCode: code, BrandName: name, ListingType: listing,
			Available: available, Size: cell(4), Supplier: cell(6),
		})
	}

	if len(products) == 0 {
		return nil, fmt.Errorf("stock report contains no product rows")
	}
	return products, nil
}

func filterProducts(products []nc.Product) []nc.Product {
	filtered := make([]nc.Product, 0)

	for _, p := range products {
		// Filter by listing type if specified
		if *listingType != "" && !strings.EqualFold(p.ListingType, *listingType) {
			continue
		}

		// Filter by minimum cases
		if p.Available < *minCases {
			continue
		}

		filtered = append(filtered, p)
	}

	return filtered
}
