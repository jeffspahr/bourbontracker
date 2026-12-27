package wake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/jeffspahr/bourbontracker/pkg/boardhttp"
	"github.com/jeffspahr/bourbontracker/pkg/nc"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// NCProduct and ReadCatalog remain available to existing Wake callers.
type NCProduct = nc.Product

func ReadCatalog(path string) (map[string]NCProduct, error) {
	return nc.ReadCatalog(path)
}

// Tracker implements store lookups for Wake County. The shared NC transport
// handles pacing, access denials and cooldowns across all clients.
type Tracker struct {
	*nc.Watch
	client *http.Client
}

func New(productsFile string) (*Tracker, error) {
	products, err := ReadCatalog(productsFile)
	if err != nil {
		return nil, err
	}
	return newTracker(products, boardhttp.New()), nil
}

func newTracker(products map[string]NCProduct, client *http.Client) *Tracker {
	t := &Tracker{client: client}
	t.Watch = nc.NewWatch("NC Wake County ABC", products, len(storeCoordinates), 0, t.searchProduct)
	return t
}

func transientNetworkError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout() ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// This POST only reads stock. Rebuild the form for each attempt and never retry
// a 200 response whose HTML fails the inventory checks.
func (t *Tracker) searchProduct(ctx context.Context, product nc.Product) ([]tracker.InventoryItem, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	const maxAttempts = 3
	const maxBody = 2 << 20
	delay := 2 * time.Second
	for attempt := 1; ; attempt++ {
		resp, err := t.requestProduct(ctx, product.NCCode)
		if err == nil && resp.StatusCode == http.StatusOK {
			var body []byte
			body, err = io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
			resp.Body.Close()
			if len(body) > maxBody {
				return nil, fmt.Errorf("oversized inventory page")
			}
			if err == nil {
				return t.parseSearchResults(product.NCCode, product, string(body))
			}
		}
		if err != nil {
			if ctx.Err() != nil || !transientNetworkError(err) {
				return nil, err
			}
		} else {
			resp.Body.Close()
			err = fmt.Errorf("unexpected status code: %d", resp.StatusCode)
			switch resp.StatusCode {
			case http.StatusRequestTimeout, http.StatusInternalServerError,
				http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
				// Retry-After and 429 already stop the host in boardhttp.
			default:
				return nil, err
			}
		}
		if attempt >= maxAttempts {
			return nil, fmt.Errorf("failed after %d attempts: %w", attempt, err)
		}
		log.Printf("Retrying Wake product %s after attempt %d: %v", product.NCCode, attempt, err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
	}
}

func (t *Tracker) requestProduct(ctx context.Context, code string) (*http.Response, error) {
	form := url.Values{"productSearch": {code}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://wakeabc.com/search-results", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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
				// Wake County MAR address 5578959 and parcel 171384 confirm
				// ZIP 27591. Keep the reported ID stable for local shelf checks.
				if address == "1455 Upward Drive Wendell, NC 27571" {
					item.StoreAddress = "1455 Upward Drive, Wendell, NC 27591"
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
