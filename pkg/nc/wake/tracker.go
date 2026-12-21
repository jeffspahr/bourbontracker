package wake

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// NCProduct represents a product from NC ABC warehouse
type NCProduct struct {
	NCCode      string `json:"nc_code"`
	BrandName   string `json:"brand_name"`
	ListingType string `json:"listing_type"`
	Size        string `json:"size"`
	Available   int    `json:"total_available"`
	Supplier    string `json:"supplier,omitempty"`
}

// Tracker implements the tracker.Tracker interface for Wake County, NC ABC
type Tracker struct {
	config          tracker.Config
	products        map[string]NCProduct // map of NC code to product info
	productsToTrack map[string]bool      // specific products to track (nil = track all)
	client          *http.Client
}

// ReadCatalog indexes tracked products, including codes with no current stock.
func ReadCatalog(productsFile string) (map[string]NCProduct, error) {
	data, err := os.ReadFile(productsFile)
	if err != nil {
		return nil, fmt.Errorf("failed to open products file: %w", err)
	}

	var productList []NCProduct
	if err := json.Unmarshal(data, &productList); err != nil {
		return nil, fmt.Errorf("failed to parse products file: %w", err)
	}

	// Create map for quick lookup
	products := make(map[string]NCProduct)
	for _, p := range productList {
		if _, duplicate := products[p.NCCode]; duplicate || strings.TrimSpace(p.NCCode) == "" {
			return nil, fmt.Errorf("missing or duplicate NC code %q", p.NCCode)
		}
		products[p.NCCode] = p
	}

	if len(products) == 0 {
		return nil, fmt.Errorf("empty NC product catalog")
	}
	return products, nil
}

// New creates a new Wake County ABC tracker.
func New(productsFile string) (*Tracker, error) {
	products, err := ReadCatalog(productsFile)
	if err != nil {
		return nil, err
	}

	client := &http.Client{
		Timeout: 30 * time.Second,
	}

	return &Tracker{
		config:          tracker.DefaultConfig(),
		products:        products,
		productsToTrack: nil, // nil means track all products
		client:          client,
	}, nil
}

// SetProductsToTrack sets specific products to track (by NC Code)
// Calling this with nil or an empty slice selects no products. A new tracker
// searches all products until a selection is explicitly set.
func (t *Tracker) SetProductsToTrack(ncCodes []string) {
	t.productsToTrack = make(map[string]bool)
	for _, code := range ncCodes {
		t.productsToTrack[code] = true
	}
}

// Name returns the tracker name
func (t *Tracker) Name() string {
	return "NC Wake County ABC"
}

// ProductCodes returns the list of product codes
func (t *Tracker) ProductCodes() []string {
	codes := make([]string, 0, len(t.products))
	for code := range t.products {
		codes = append(codes, code)
	}
	return codes
}

// ListingType returns the current catalog listing for an NC code.
func (t *Tracker) ListingType(code string) string {
	return t.products[code].ListingType
}

// StoreCount returns the number of known Wake County stores.
func (t *Tracker) StoreCount() int {
	return len(storeCoordinates)
}

// Track queries Wake County inventory and returns items
func (t *Tracker) Track() ([]tracker.InventoryItem, error) {
	for code := range t.productsToTrack {
		if _, ok := t.products[code]; !ok {
			return nil, fmt.Errorf("unknown selected product %q", code)
		}
	}
	type result struct {
		items []tracker.InventoryItem
		err   error
	}

	// Count how many products we'll actually search
	productsToSearch := 0
	for ncCode := range t.products {
		if t.productsToTrack == nil || t.productsToTrack[ncCode] {
			productsToSearch++
		}
	}

	if productsToSearch == 0 {
		fmt.Fprintf(log.Writer(), "  No products need updating (all data is fresh)\n")
		return []tracker.InventoryItem{}, nil
	}

	fmt.Fprintf(log.Writer(), "  Searching %d/%d products\n", productsToSearch, len(t.products))

	// Create buffered channel for results
	results := make(chan result, productsToSearch)

	// Limit concurrent requests to avoid overwhelming the server and prevent 429 errors
	const maxConcurrent = 3
	semaphore := make(chan struct{}, maxConcurrent)

	// Search by NC Code for each product concurrently
	for ncCode, product := range t.products {
		// Skip if we have a specific product list and this product isn't in it
		if t.productsToTrack != nil && !t.productsToTrack[ncCode] {
			continue
		}

		ncCode := ncCode // capture for goroutine
		product := product

		semaphore <- struct{}{} // acquire semaphore

		go func() {
			defer func() { <-semaphore }() // release semaphore

			// Rate limiting: 1 second delay per request to avoid 429 errors
			time.Sleep(1000 * time.Millisecond)

			items, err := t.searchProduct(ncCode, product)
			if err != nil {
				fmt.Fprintf(log.Writer(), "  ERROR searching %s: %v\n", ncCode, err)
			} else if len(items) > 0 {
				fmt.Fprintf(log.Writer(), "  Found %d items for %s (%s)\n", len(items), ncCode, product.BrandName)
			}

			if err != nil {
				err = fmt.Errorf("product %s: %w", ncCode, err)
			}
			results <- result{items: items, err: err}
		}()
	}

	// Collect results
	var allItems []tracker.InventoryItem
	var firstErr error
	failed := 0
	for i := 0; i < productsToSearch; i++ {
		res := <-results
		if res.err == nil {
			allItems = append(allItems, res.items...)
		} else {
			failed++
			if firstErr == nil {
				firstErr = res.err
			}
		}
	}
	if failed > 0 {
		return nil, fmt.Errorf("incomplete refresh: %d of %d products failed: %w", failed, productsToSearch, firstErr)
	}

	return allItems, nil
}

// searchProduct searches for a specific product by NC Code and parses results
func (t *Tracker) searchProduct(ncCode string, product NCProduct) ([]tracker.InventoryItem, error) {
	// Try searching by NC Code first
	formData := url.Values{}
	formData.Set("productSearch", ncCode)

	req, err := http.NewRequest("POST", "https://wakeabc.com/search-results", strings.NewReader(formData.Encode()))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Set headers to mimic browser
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36")
	req.Header.Set("Referer", "https://wakeabc.com/search-our-inventory/")

	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to search product: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// Read and parse HTML
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	return t.parseSearchResults(ncCode, product, string(body))
}

// parseSearchResults extracts inventory items from HTML
func (t *Tracker) parseSearchResults(ncCode string, product NCProduct, html string) ([]tracker.InventoryItem, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML: %w", err)
	}

	results := doc.Find("#productSearchResults")
	if results.Length() != 1 {
		return nil, fmt.Errorf("missing or ambiguous product search results")
	}
	products := results.Find("div.wake-product")
	if products.Length() == 0 {
		// This exact, scoped marker is emitted by Wake for a valid no-match
		// search. An arbitrary HTTP 200 page must never clear cached stock.
		noMatch := false
		results.ChildrenFiltered("p").Each(func(_ int, p *goquery.Selection) {
			if strings.TrimSpace(p.Text()) == "Sorry, your search did not return any results." {
				noMatch = true
			}
		})
		if noMatch {
			return []tracker.InventoryItem{}, nil
		}
		return nil, fmt.Errorf("unrecognized empty search results for product %s", ncCode)
	}

	var items []tracker.InventoryItem
	var parseErr error
	matched := false
	now := time.Now()

	// Find all product divs
	products.Each(func(i int, s *goquery.Selection) {
		if extractPLU(s.Find("small").Text()) != ncCode {
			return
		}
		if matched {
			parseErr = fmt.Errorf("ambiguous results for product %s", ncCode)
			return
		}
		matched = true
		// Extract product name
		productName := strings.TrimSpace(s.Find("h4").Text())
		if productName == "" {
			parseErr = fmt.Errorf("missing name for product %s", ncCode)
			return
		}

		// Check if out of stock
		outOfStock := s.Find("p.out-of-stock").Length() > 0
		if outOfStock {
			if strings.TrimSpace(s.Find("p.out-of-stock").Text()) != "All Locations Out of Stock" || s.Find("div.inventory-collapse li").Length() > 0 {
				parseErr = fmt.Errorf("unrecognized or conflicting out-of-stock response for product %s", ncCode)
			}
			// Skip out of stock items
			return
		}

		// Extract store inventory
		stores := s.Find("div.inventory-collapse ul li")
		if stores.Length() == 0 {
			parseErr = fmt.Errorf("missing inventory or out-of-stock marker for product %s", ncCode)
			return
		}
		seen := make(map[string]bool)
		stores.Each(func(j int, store *goquery.Selection) {
			// Extract address
			addressHTML, _ := store.Find("span.address").Html()
			address := parseAddress(addressHTML)

			// Extract quantity
			quantityText := store.Find("span.quantity").Text()
			quantityMatch := quantityPattern.FindStringSubmatch(quantityText)
			if address == "" || seen[address] || len(quantityMatch) != 2 {
				parseErr = fmt.Errorf("invalid store inventory for product %s", ncCode)
				return
			}
			seen[address] = true
			quantity, err := strconv.Atoi(strings.ReplaceAll(quantityMatch[1], ",", ""))
			if err != nil {
				parseErr = fmt.Errorf("invalid quantity for product %s: %w", ncCode, err)
				return
			}

			if quantity > 0 {
				// Get store coordinates
				location, found := getStoreLocation(address)
				if !found {
					fmt.Fprintf(log.Writer(), "  WARNING: No coordinates found for address: %s\n", address)
					fmt.Fprintf(log.Writer(), "  Run ./scripts/update-wake-geocoding.sh to update store coordinates\n")
				}

				// Extract street address for display (more readable than full address)
				storeDisplayName := getStoreDisplayName(address)

				// Wake ABC doesn't have individual product or store pages, and their search
				// uses POST (not linkable). Link to search page where users can search manually.
				storeURL := "https://wakeabc.com/search-our-inventory/"

				// Create inventory item
				item := tracker.InventoryItem{
					Timestamp:   now,
					ProductName: tracker.NormalizeProductName(productName),
					ProductID:   ncCode, // Use NC Code as product ID
					Location:    location,
					Quantity:    quantity,
					StoreID:     storeDisplayName, // Use readable street address
					StoreURL:    storeURL,
					State:       "NC",
					County:      "Wake",
					ListingType: product.ListingType, // Add listing type
				}
				items = append(items, item)
			}
		})
	})
	if parseErr != nil {
		return nil, parseErr
	}
	if !matched {
		return nil, fmt.Errorf("search results did not contain requested product %s", ncCode)
	}

	return items, nil
}

// extractPLU extracts PLU number from text like "PLU: 18010"
func extractPLU(text string) string {
	re := regexp.MustCompile(`PLU:\s*(\d+)`)
	matches := re.FindStringSubmatch(text)
	if len(matches) > 1 {
		return matches[1]
	}
	return "unknown"
}

var quantityPattern = regexp.MustCompile(`^\s*(\d+(?:,\d{3})*)\s+in stock\s*$`)

// parseAddress extracts clean address from HTML like "7200 Sandy Fork Rd.<br/>Raleigh, NC 27609"
func parseAddress(htmlAddress string) string {
	// Replace <br/> with space
	address := strings.ReplaceAll(htmlAddress, "<br/>", " ")
	address = strings.ReplaceAll(address, "<br>", " ")
	// Remove extra spaces
	address = strings.Join(strings.Fields(address), " ")
	return address
}

// getStoreDisplayName extracts a readable store name from the full address
// Example: "7200 Sandy Fork Rd. Raleigh, NC 27609" -> "7200 Sandy Fork Rd, Raleigh"
func getStoreDisplayName(address string) string {
	// Split by comma to separate street from city/state/zip
	parts := strings.Split(address, ",")
	if len(parts) >= 2 {
		street := strings.TrimSpace(parts[0])
		city := strings.TrimSpace(parts[1])

		// Remove trailing period from street if present
		street = strings.TrimSuffix(street, ".")

		// Return "street, city" format
		return fmt.Sprintf("%s, %s", street, city)
	}

	// Fallback: return full address with periods removed
	return strings.ReplaceAll(address, ".", "")
}

// sanitizeStoreID creates a store ID from address
func sanitizeStoreID(address string) string {
	// Extract just the street address (before city)
	parts := strings.Split(address, ",")
	if len(parts) > 0 {
		street := strings.TrimSpace(parts[0])
		// Remove special characters
		street = regexp.MustCompile(`[^a-zA-Z0-9]+`).ReplaceAllString(street, "-")
		street = strings.Trim(street, "-")
		street = strings.ToLower(street)
		return street
	}
	return "unknown"
}
