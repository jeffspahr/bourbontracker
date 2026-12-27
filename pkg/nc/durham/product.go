package durham

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

const baseURL = "https://www.durhamabc.com"

// Street names and directions coordinates from https://www.durhamabc.com/stores.
// Match both the number and street so a relocation cannot inherit a stale pin.
var stores = map[string]struct {
	street   string
	location tracker.Location
}{
	"1":  {"1928 Holloway Street", tracker.Location{Latitude: 35.9920, Longitude: -78.8673}},
	"3":  {"2806 Hillsborough Road", tracker.Location{Latitude: 36.0136, Longitude: -78.9321}},
	"4":  {"2525 Page Rd", tracker.Location{Latitude: 35.9206, Longitude: -78.8111}},
	"5":  {"115 Sherron Road", tracker.Location{Latitude: 35.9757, Longitude: -78.7927}},
	"7":  {"1517 Glenn School Rd, Suite #8", tracker.Location{Latitude: 36.0271, Longitude: -78.8423}},
	"8":  {"5122 N. Roxboro Street, Unit 100", tracker.Location{Latitude: 36.0700, Longitude: -78.9067}},
	"10": {"5608 Hwy 55", tracker.Location{Latitude: 35.8865, Longitude: -78.8955}},
	"11": {"3620 Durham-Chapel Hill Blvd", tracker.Location{Latitude: 35.9720, Longitude: -78.9495}},
	"12": {"1515 North Pointe Drive, Suite 101", tracker.Location{Latitude: 36.0277, Longitude: -78.9149}},
	"14": {"1112 NC-54", tracker.Location{Latitude: 35.9198, Longitude: -78.9580}},
}

var (
	summaryPattern = regexp.MustCompile(`^Available at ([0-9]+) of ([0-9]+) stores? · ([0-9]+(?:,[0-9]{3})*) bottles? total$`)
	stockPattern   = regexp.MustCompile(`^In Stock \(([0-9]+(?:,[0-9]{3})*)\)$`)
	storePattern   = regexp.MustCompile(`^/stores/([1-9][0-9]*)$`)
)

func clean(s *goquery.Selection) string {
	return strings.Join(strings.Fields(s.Text()), " ")
}

// Keep the five-digit NC code on output even if the board renders a numeric PLU.
func matchesCode(got, code string) bool {
	return got == code || got != "" && got == strings.TrimLeft(code, "0")
}

// The same brand can occur under several PLUs for different bottle sizes.
func productName(product nc.Product) string {
	size := strings.TrimSpace(product.Size)
	if raw, ok := strings.CutSuffix(strings.ToUpper(size), "L"); ok {
		if liters, err := strconv.ParseFloat(raw, 64); err == nil && liters > 0 && liters < 100 {
			if liters < 1 {
				size = strconv.FormatFloat(liters*1000, 'f', -1, 64) + " ml"
			} else {
				size = strconv.FormatFloat(liters, 'f', -1, 64) + " L"
			}
		}
	}
	return tracker.NormalizeProductName(product.BrandName + " " + size)
}

func parseProduct(product nc.Product, status int, body io.Reader) ([]tracker.InventoryItem, error) {
	if status != http.StatusOK && status != http.StatusNotFound {
		return nil, fmt.Errorf("unexpected HTTP status %d", status)
	}
	reader := &io.LimitedReader{R: body, N: 1 << 20}
	doc, err := goquery.NewDocumentFromReader(reader)
	if err != nil {
		return nil, err
	}
	if reader.N == 0 {
		return nil, fmt.Errorf("oversized product page")
	}
	main := doc.Find("#main")
	heading := main.Find("h1")
	if main.Length() != 1 || heading.Length() != 1 || clean(heading) == "" {
		return nil, fmt.Errorf("missing or ambiguous product header")
	}
	details := heading.NextFiltered("p")
	table := main.Find("table")
	// Only Durham's product-specific 404 proves that the requested PLU is
	// absent. A generic 404, block page or truncated table must fail the scan.
	if status == http.StatusNotFound {
		number, found := strings.CutPrefix(clean(details), "We couldn't find product #")
		number, complete := strings.CutSuffix(number, ".")
		if clean(heading) == "Product Not Found" && found && complete && matchesCode(number, product.NCCode) &&
			main.Find("table, [data-in-stock]").Length() == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("unrecognized product 404")
	}
	plu, found := strings.CutPrefix(clean(details.ChildrenFiltered("span").First()), "PLU ")
	if !found || !matchesCode(plu, product.NCCode) {
		return nil, fmt.Errorf("missing or mismatched PLU")
	}
	summary := clean(heading.Closest("section").NextFiltered("section").Find("p"))
	if summary == "Not currently stocked at any retail location." &&
		clean(main.Find("h2")) == "Not currently stocked" && main.Find("table, [data-in-stock]").Length() == 0 {
		return nil, nil
	}
	totals := summaryPattern.FindStringSubmatch(summary)
	if totals == nil || table.Length() != 1 || clean(main.Find("h2")) != "Store Availability" {
		return nil, fmt.Errorf("missing or invalid availability summary")
	}
	base := tracker.InventoryItem{
		Timestamp:   time.Now().UTC(),
		ProductID:   product.NCCode,
		ProductName: productName(product),
		PriceCents:  tracker.ParsePriceCents(clean(details.NextFiltered("div"))),
		State:       "NC",
		Board:       "Durham",
		County:      "Durham",
		ListingType: product.ListingType,
	}
	return parseStores(base, table, totals)
}

func parseStores(base tracker.InventoryItem, table *goquery.Selection, totals []string) ([]tracker.InventoryItem, error) {
	// Parse just the desktop table. Mobile cards repeat every stock result.
	headers := table.Find("thead th")
	if headers.Length() != 6 || clean(headers.Eq(0)) != "Store" || clean(headers.Eq(1)) != "Address" || clean(headers.Eq(4)) != "Availability" {
		return nil, fmt.Errorf("unrecognized store table")
	}
	seen := make(map[string]bool)
	var items []tracker.InventoryItem
	var stocked, bottles int
	for i, row := range table.Find("tbody tr").EachIter() {
		cells := row.ChildrenFiltered("td")
		link := cells.Eq(0).Find("a")
		store := storePattern.FindStringSubmatch(link.AttrOr("href", ""))
		if cells.Length() != headers.Length() || link.Length() != 1 || store == nil || seen[store[1]] {
			return nil, fmt.Errorf("invalid or duplicate store row %d", i+1)
		}
		number := store[1]
		seen[number] = true
		stock := clean(cells.Eq(4))
		flag := row.AttrOr("data-in-stock", "")
		var quantity int64
		if flag != "false" || stock != "Out of Stock" {
			match := stockPattern.FindStringSubmatch(stock)
			if flag != "true" || match == nil {
				return nil, fmt.Errorf("invalid availability at store %s", number)
			}
			var err error
			quantity, err = strconv.ParseInt(strings.ReplaceAll(match[1], ",", ""), 10, 32)
			if err != nil || quantity <= 0 {
				return nil, fmt.Errorf("invalid quantity at store %s", number)
			}
			stocked++
			bottles += int(quantity)
		}
		address := cells.Eq(1).ChildrenFiltered("div")
		info, ok := stores[number]
		if !ok || address.Length() != 2 || clean(address.First()) != info.street || clean(address.Last()) == "" {
			return nil, fmt.Errorf("unknown or relocated store %s", number)
		}
		item := base
		// https://www.durhamabc.com/mixed-beverage lists 10 and 11 as MXB
		// pickup points. Durham does not split their counts by customer type.
		item.MixedUse = number == "10" || number == "11"
		if !item.MixedUse && cells.Eq(0).Find(`[aria-label="Mixed Beverage"]`).Length() > 0 {
			return nil, fmt.Errorf("unexpected mixed-beverage location %s", number)
		}
		item.StoreID = "durham-store-" + number
		item.StoreAddress = info.street + ", " + clean(address.Last())
		item.StoreURL = baseURL + "/stores/" + number
		item.Location = info.location
		item.Quantity = int(quantity)
		items = append(items, item)
	}
	if len(seen) == 0 || totals[1] != strconv.Itoa(stocked) || totals[2] != strconv.Itoa(len(seen)) ||
		strings.ReplaceAll(totals[3], ",", "") != strconv.Itoa(bottles) {
		return nil, fmt.Errorf("store rows disagree with product totals")
	}
	return items, nil
}
