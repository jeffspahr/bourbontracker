package wake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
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

// Track queries Wake County inventory and returns items.
func (t *Tracker) Track() ([]tracker.InventoryItem, error) {
	return t.TrackContext(context.Background())
}

// TrackContext cancels outstanding searches as soon as a complete snapshot is impossible.
func (t *Tracker) TrackContext(ctx context.Context) ([]tracker.InventoryItem, error) {
	for code := range t.productsToTrack {
		if _, ok := t.products[code]; !ok {
			return nil, fmt.Errorf("unknown selected product %q", code)
		}
	}
	codes := make(chan string, len(t.products))
	for code := range t.products {
		if t.productsToTrack == nil || t.productsToTrack[code] {
			codes <- code
		}
	}
	close(codes)
	count := len(codes)
	if count == 0 {
		log.Print("No products need updating (all data is fresh)")
		return []tracker.InventoryItem{}, nil
	}

	log.Printf("Searching %d/%d products", count, len(t.products))
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var pause requestPause
	var workers sync.WaitGroup
	var mu sync.Mutex
	var inventory []tracker.InventoryItem
	const maxConcurrent = 3
	for range min(maxConcurrent, count) {
		workers.Go(func() {
			for code := range codes {
				items, err := t.searchProduct(ctx, &pause, code)
				if err != nil {
					cancel(fmt.Errorf("incomplete refresh: product %s: %w", code, err))
					return
				}
				if len(items) > 0 {
					log.Printf("Found %d items for %s (%s)", len(items), code, t.products[code].BrandName)
					mu.Lock()
					inventory = append(inventory, items...)
					mu.Unlock()
				}
			}
		})
	}
	workers.Wait()
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	return inventory, nil
}

// A rate limit applies to the whole scan. Workers recheck after waking because
// another response might have extended the pause while they were waiting.
type requestPause struct {
	mu    sync.Mutex
	until time.Time
}

func (p *requestPause) extend(delay time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if until := time.Now().Add(delay); until.After(p.until) {
		p.until = until
	}
}

func (p *requestPause) wait(ctx context.Context, delay time.Duration) error {
	next := time.Now().Add(delay)
	for {
		p.mu.Lock()
		if p.until.After(next) {
			next = p.until
		}
		p.mu.Unlock()
		if deadline, ok := ctx.Deadline(); ok && !next.Before(deadline) {
			return fmt.Errorf("retry delay exceeds lookup deadline")
		}
		wait := time.Until(next)
		if wait <= 0 {
			return ctx.Err()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

func retryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	// ParseUint saturates at the 32-bit limit, well beyond the lookup deadline.
	if seconds, err := strconv.ParseUint(header, 10, 32); err == nil || errors.Is(err, strconv.ErrRange) {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(header); err == nil {
		return time.Until(date)
	}
	return 0
}

func transientNetworkError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout() ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// This POST only reads stock. Rebuild the form for each attempt and never retry
// a 200 response whose HTML fails the inventory checks.
func (t *Tracker) searchProduct(ctx context.Context, pause *requestPause, code string) ([]tracker.InventoryItem, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	const maxAttempts = 3
	delay := time.Second
	for attempt := 1; ; attempt++ {
		if err := pause.wait(ctx, delay); err != nil {
			return nil, err
		}
		resp, err := t.requestProduct(ctx, code)
		if err == nil && resp.StatusCode == http.StatusOK {
			var body []byte
			body, err = io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil {
				return t.parseSearchResults(code, t.products[code], string(body))
			}
		}
		delay *= 2
		if err != nil {
			if ctx.Err() != nil || !transientNetworkError(err) {
				return nil, err
			}
		} else {
			resp.Body.Close()
			err = fmt.Errorf("unexpected status code: %d", resp.StatusCode)
			switch resp.StatusCode {
			case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
				http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				serverDelay := retryAfter(resp.Header.Get("Retry-After"))
				if resp.StatusCode == http.StatusTooManyRequests || serverDelay > 0 {
					pause.extend(max(delay, serverDelay))
				}
			default:
				return nil, err
			}
		}
		if attempt >= maxAttempts {
			return nil, fmt.Errorf("failed after %d attempts: %w", attempt, err)
		}
		log.Printf("Retrying Wake product %s after attempt %d: %v", code, attempt, err)
	}
}

func (t *Tracker) requestProduct(ctx context.Context, code string) (*http.Response, error) {
	form := url.Values{"productSearch": {code}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://wakeabc.com/search-results", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36")
	req.Header.Set("Referer", "https://wakeabc.com/search-our-inventory/")
	return t.client.Do(req)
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

		// Wake publishes the bottle price once per PLU, above the store list.
		var priceCents int
		if price := s.Find("span.price"); price.Length() == 1 {
			priceCents = tracker.ParsePriceCents(price.Text())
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
					PriceCents:  priceCents,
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
