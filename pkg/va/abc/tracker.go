package abc

import (
	"bufio"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/boardhttp"
	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// Tracker implements the tracker.Tracker interface for Virginia ABC
type Tracker struct {
	config   tracker.Config
	client   *http.Client
	stores   []string
	products map[string]string
	waitTime int
}

// payloadIn represents the Virginia ABC API response
type payloadIn struct {
	Products []struct {
		ProductID string `json:"productId"`
		StoreInfo struct {
			Distance    interface{} `json:"distance"`
			Latitude    float64     `json:"latitude"`
			Longitude   float64     `json:"longitude"`
			PhoneNumber struct {
				AreaCode             string `json:"AreaCode"`
				FormattedPhoneNumber string `json:"FormattedPhoneNumber"`
				LineNumber           string `json:"LineNumber"`
				Prefix               string `json:"Prefix"`
			} `json:"phoneNumber"`
			Quantity *int `json:"quantity"`
			StoreID  int  `json:"storeId"`
		} `json:"storeInfo"`
	} `json:"products"`
	URL string `json:"url"`
}

// New creates a new Virginia ABC tracker
func New(storesFile, productsFile string) (*Tracker, error) {
	t := &Tracker{
		config:   tracker.DefaultConfig(),
		client:   boardhttp.New(),
		waitTime: 1,
	}
	t.client.Timeout = t.config.Timeout

	// Load stores
	if err := t.loadStores(storesFile); err != nil {
		return nil, fmt.Errorf("failed to load stores: %w", err)
	}

	// Load products
	if err := t.loadProducts(productsFile); err != nil {
		return nil, fmt.Errorf("failed to load products: %w", err)
	}

	return t, nil
}

// loadStores reads the store list from a file
func (t *Tracker) loadStores(filename string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	seen := make(map[int]bool)
	for scanner.Scan() {
		value := strings.TrimSpace(scanner.Text())
		if value == "" {
			continue
		}
		id, err := strconv.Atoi(value)
		if err != nil || id < 0 || seen[id] {
			return fmt.Errorf("invalid or duplicate store number %q", value)
		}
		seen[id] = true
		t.stores = append(t.stores, strconv.Itoa(id))
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if len(t.stores) == 0 {
		return fmt.Errorf("empty store list")
	}
	return nil
}

// loadProducts reads the product list from a JSON file
func (t *Tracker) loadProducts(filename string) error {
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()

	if err := json.NewDecoder(file).Decode(&t.products); err != nil {
		return err
	}
	if len(t.products) == 0 {
		return fmt.Errorf("empty VA product catalog")
	}
	for code, name := range t.products {
		if strings.TrimSpace(code) == "" || strings.TrimSpace(name) == "" {
			return fmt.Errorf("missing product ID or name for %q", code)
		}
	}
	return nil
}

// Name returns the tracker name
func (t *Tracker) Name() string {
	return "VA ABC"
}

// ProductCodes returns the list of product codes
func (t *Tracker) ProductCodes() []string {
	codes := make([]string, 0, len(t.products))
	for code := range t.products {
		codes = append(codes, code)
	}
	return codes
}

// StoreCount returns the number of stores
func (t *Tracker) StoreCount() int {
	return len(t.stores)
}

// Track queries all stores and returns inventory items.
//
// NOTE: Sequential requests are intentional. The VA ABC API does not support bulk queries:
// - Multiple storeNumbers in one request returns HTTP 400
// - No product-based or statewide inventory endpoints exist
// - Parallel goroutines were tested but triggered aggressive rate limiting (429/503)
// See CLAUDE.md for full research details (January 2026).
func (t *Tracker) Track() ([]tracker.InventoryItem, error) {
	var inventory []tracker.InventoryItem
	refreshedStores := 0

	attempts := 0
	productListString := strings.Join(t.ProductCodes(), ",")
	for h := 0; h < len(t.stores); h++ {
		// Sleep before each request except the first
		if h > 0 {
			time.Sleep(t.config.BaseDelay)
		}

		req, err := http.NewRequest("GET", "https://www.abc.virginia.gov/webapi/inventory/mystore", nil)
		if err != nil {
			return nil, err
		}

		req.Header.Add("Content-type", "application/json")
		req.Header.Add("Accept", "application/json")
		req.Header.Add("Referer", "https://www.abc.virginia.gov/")

		q := req.URL.Query()
		q.Add("storeNumbers", t.stores[h])
		q.Add("productCodes", productListString)
		req.URL.RawQuery = q.Encode()

		resp, err := t.client.Do(req)
		if err != nil {
			return nil, err
		}

		const maxResponse = 2 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(body) > maxResponse {
			return nil, fmt.Errorf("oversized response for store %s", t.stores[h])
		}

		// Handle non-200 responses
		if resp.StatusCode != 200 {
			// The checked-in store list can outlive a store. Only this exact,
			// store-specific API response confirms that it is no longer in the
			// inventory catalog. Other HTTP 400s remain refresh failures.
			if IsNonexistentStore(resp.StatusCode, body, t.stores[h]) {
				attempts = 0
				fmt.Fprintf(os.Stderr, "VA ABC confirms store %s does not exist; excluding it from this refresh\n", t.stores[h])
				continue
			}
			// boardhttp stops the entire run for denials, 429 and Retry-After.
			switch resp.StatusCode {
			case http.StatusRequestTimeout, http.StatusInternalServerError,
				http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			default:
				return nil, fmt.Errorf("incomplete refresh: store %s returned HTTP %d", t.stores[h], resp.StatusCode)
			}
			attempts++
			fmt.Fprintf(os.Stderr, "Got HTTP %d for store %s (retry %d, backoff %ds)\n",
				resp.StatusCode, t.stores[h], attempts, t.waitTime)

			// Missing stores make this snapshot incomplete. Never publish the
			// successful subset as if it were a complete inventory refresh.
			if attempts >= t.config.MaxRetries {
				return nil, fmt.Errorf("incomplete refresh: store %s failed after %d attempts (HTTP %d)",
					t.stores[h], attempts, resp.StatusCode)
			}

			time.Sleep(time.Duration(t.waitTime) * time.Second)
			t.waitTime = t.waitTime * 2
			if t.waitTime > 512 {
				t.waitTime = 512 // Cap backoff
			}
			h-- // Retry this store
			continue
		}

		attempts = 0
		// Gradually reduce backoff on success
		if t.waitTime > 1 {
			t.waitTime = t.waitTime / 2
		}

		// Parse response
		var pIn payloadIn
		if err := json.Unmarshal(body, &pIn); err != nil {
			return nil, fmt.Errorf("failed to parse response for store %s: %w", t.stores[h], err)
		}
		if pIn.Products == nil {
			return nil, fmt.Errorf("missing products in response for store %s", t.stores[h])
		}
		refreshedStores++

		seen := make(map[string]bool)
		for _, product := range pIn.Products {
			store := product.StoreInfo
			code := product.ProductID
			name, known := t.products[code]
			if !known || seen[code] || store.Quantity == nil ||
				(store.StoreID != 0 && strconv.Itoa(store.StoreID) != t.stores[h]) {
				return nil, fmt.Errorf("invalid product %q for store %s", code, t.stores[h])
			}
			seen[code] = true
			if *store.Quantity <= 0 {
				continue
			}
			now := time.Now()
			price := priceFor(code, now)
			item := tracker.InventoryItem{
				Timestamp:   now,
				PriceCents:  price.cents,
				PriceMonth:  price.month,
				ProductName: tracker.NormalizeProductName(name),
				ProductID:   code,
				Location:    tracker.Location{Latitude: store.Latitude, Longitude: store.Longitude},
				Quantity:    *store.Quantity,
				StoreID:     t.stores[h],
				StoreURL:    "https://www.abc.virginia.gov/stores/" + t.stores[h],
				State:       "VA",
			}
			inventory = append(inventory, item)
		}
	}

	// An all-missing response could indicate an upstream catalog outage.
	// Do not replace the entire inventory with an unverified empty snapshot.
	if len(t.stores) > 0 && refreshedStores == 0 {
		return nil, fmt.Errorf("incomplete refresh: no stores returned inventory")
	}
	return inventory, nil
}

// IsNonexistentStore recognizes only the explicit API response for this store.
func IsNonexistentStore(status int, body []byte, store string) bool {
	if status != http.StatusBadRequest {
		return false
	}
	const message = "No Store exists for store number '%s'"
	got := strings.TrimSpace(html.UnescapeString(string(body)))
	if got == fmt.Sprintf(message, store) {
		return true
	}
	// ABC can echo short numeric store IDs padded to three digits (78 as 078).
	if len(store) == 0 || len(store) >= 3 || strings.Trim(store, "0123456789") != "" {
		return false
	}
	return got == fmt.Sprintf(message, strings.Repeat("0", 3-len(store))+store)
}
