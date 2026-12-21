package abc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
)

// Tracker implements the tracker.Tracker interface for Virginia ABC
type Tracker struct {
	config   tracker.Config
	stores   []string
	products map[string]string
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
	t := &Tracker{config: tracker.DefaultConfig()}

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
func (t *Tracker) Track() ([]tracker.InventoryItem, error) {
	items, _, err := t.TrackWithStats(context.Background())
	return items, err
}

// TrackWithStats keeps requests sequential and returns totals even on failure.
func (t *Tracker) TrackWithStats(ctx context.Context) ([]tracker.InventoryItem, tracker.RequestStats, error) {
	var inventory []tracker.InventoryItem
	var stats tracker.RequestStats
	refreshedStores := 0
	products := strings.Join(t.ProductCodes(), ",")
	client := &http.Client{Timeout: t.config.Timeout}
	for i, storeID := range t.stores {
		if i > 0 {
			if err := tracker.WaitUntil(ctx, time.Now().Add(t.config.BaseDelay)); err != nil {
				return nil, stats, err
			}
		}
		pIn, err := t.lookupStore(ctx, client, storeID, products, &stats)
		if err != nil {
			return nil, stats, fmt.Errorf("incomplete refresh: store %s: %w", storeID, err)
		}
		if pIn == nil {
			fmt.Fprintf(os.Stderr, "VA ABC confirms store %s does not exist; excluding it from this refresh\n", storeID)
			continue
		}
		refreshedStores++

		seen := make(map[string]bool)
		for _, product := range pIn.Products {
			store := product.StoreInfo
			code := product.ProductID
			name, known := t.products[code]
			if !known || seen[code] || store.Quantity == nil ||
				(store.StoreID != 0 && strconv.Itoa(store.StoreID) != storeID) {
				return nil, stats, fmt.Errorf("invalid product %q for store %s", code, storeID)
			}
			seen[code] = true
			if *store.Quantity <= 0 {
				continue
			}
			item := tracker.InventoryItem{
				Timestamp:   time.Now(),
				ProductName: tracker.NormalizeProductName(name),
				ProductID:   code,
				Location:    tracker.Location{Latitude: store.Latitude, Longitude: store.Longitude},
				Quantity:    *store.Quantity,
				StoreID:     storeID,
				StoreURL:    "https://www.abc.virginia.gov/stores/" + storeID,
				State:       "VA",
			}
			inventory = append(inventory, item)
		}
	}

	// An all-missing response could indicate an upstream catalog outage.
	// Do not replace the entire inventory with an unverified empty snapshot.
	if len(t.stores) > 0 && refreshedStores == 0 {
		return nil, stats, fmt.Errorf("incomplete refresh: no stores returned inventory")
	}
	return inventory, stats, nil
}

// A nil result without an error is reserved for a confirmed retired store.
func (t *Tracker) lookupStore(ctx context.Context, client *http.Client, storeID, products string, stats *tracker.RequestStats) (*payloadIn, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.abc.virginia.gov/webapi/inventory/mystore", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Referer", "https://www.abc.virginia.gov/")
	q := req.URL.Query()
	q.Set("storeNumbers", storeID)
	q.Set("productCodes", products)
	req.URL.RawQuery = q.Encode()

	backoff := time.Second
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		stats.Requests++
		if attempt > 1 {
			stats.Retries++
		}
		resp, err := client.Do(req)
		retryStatus := err == nil && tracker.TransientStatus(resp.StatusCode)
		var data *payloadIn
		var serverDelay time.Duration
		var limited bool
		if retryStatus {
			resp.Body.Close()
			limited = resp.StatusCode == http.StatusTooManyRequests
			if limited {
				stats.RateLimited++
			} else if resp.StatusCode == http.StatusServiceUnavailable {
				stats.Unavailable++
			}
			serverDelay = tracker.RetryAfter(resp.Header.Get("Retry-After"))
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		} else if err == nil {
			data, err = readStore(resp, storeID)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil || (!retryStatus && !tracker.TransientNetworkError(err)) {
			return data, err
		}
		if attempt >= t.config.MaxRetries {
			return nil, fmt.Errorf("failed after %d attempts: %w", attempt, err)
		}
		delay := max(backoff, serverDelay)
		fmt.Fprintf(os.Stderr, "Retrying VA store %s after attempt %d in %v: %v\n", storeID, attempt, delay, err)
		start := time.Now()
		err = tracker.WaitUntil(ctx, start.Add(delay))
		if limited || serverDelay > 0 {
			stats.Cooldown += time.Since(start)
		}
		if err != nil {
			return nil, err
		}
		backoff *= 2
	}
}

func readStore(resp *http.Response, storeID string) (*payloadIn, error) {
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusBadRequest {
		body, err := io.ReadAll(resp.Body)
		if err == nil && IsNonexistentStore(resp.StatusCode, body, storeID) {
			return nil, nil
		}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var data payloadIn
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if data.Products == nil {
		return nil, fmt.Errorf("missing products in response")
	}
	return &data, nil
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
