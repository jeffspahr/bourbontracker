package tracker

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// InventoryItem represents a single bourbon product at a specific store location
type InventoryItem struct {
	Timestamp        time.Time `json:"@timestamp"`
	SourceDate       string    `json:"bt.sourceDate,omitempty"` // YYYY-MM-DD as reported by the board
	ProductName      string    `json:"bt.productName"`
	ProductID        string    `json:"bt.productId"`
	Location         Location  `json:"geo.location"`
	PriceCents       int       `json:"bt.priceCents,omitempty"` // USD per bottle, zero when unavailable
	PriceMonth       string    `json:"bt.priceMonth,omitempty"` // YYYY-MM for dated list prices
	Quantity         int       `json:"bt.quantity"`
	UnchangedSince   int64     `json:"bt.unchangedSince,omitempty"`   // Unix seconds, Wake only
	PreviousQuantity int       `json:"bt.previousQuantity,omitempty"` // Last observed count when it changed
	StoreID          string    `json:"bt.storeId"`
	StoreAddress     string    `json:"bt.storeAddress,omitempty"`
	MixedUse         bool      `json:"bt.mixedUse,omitempty"` // Count may include mixed-beverage orders
	StoreURL         string    `json:"bt.storeurl"`
	State            string    `json:"bt.state"`           // VA, NC, etc.
	Board            string    `json:"bt.board,omitempty"` // NC ABC board (may differ from the county)
	County           string    `json:"bt.county"`          // For NC counties
	ListingType      string    `json:"bt.listingType"`     // Listed, Limited, Allocation, Barrel, Christmas
}

var pricePattern = regexp.MustCompile(`^\$?([0-9]+|[0-9]{1,3}(?:,[0-9]{3})+)(?:\.([0-9]{1,2}))?(?: USD)?$`)

// ParsePriceCents converts a retail dollar amount to cents without rounding.
// Missing or ambiguous prices must never prevent a stock update.
func ParsePriceCents(raw string) int {
	parts := pricePattern.FindStringSubmatch(strings.TrimSpace(raw))
	if parts == nil {
		return 0
	}
	dollars := strings.ReplaceAll(parts[1], ",", "")
	fraction := (parts[2] + "00")[:2]
	cents, err := strconv.ParseInt(dollars+fraction, 10, 32)
	if err != nil {
		return 0
	}
	return int(cents)
}

// Location represents geographic coordinates
type Location struct {
	Latitude  float64 `json:"lat"`
	Longitude float64 `json:"lon"`
}

// Tracker is the interface that all state/county trackers must implement
type Tracker interface {
	// Name returns the tracker name (e.g., "VA ABC", "NC Wake County")
	Name() string

	// Track queries the inventory and returns all items with quantity > 0
	Track() ([]InventoryItem, error)

	// ProductCodes returns the list of product codes this tracker should search for
	ProductCodes() []string

	// StoreCount returns the number of stores this tracker queries
	StoreCount() int
}

// Config holds common configuration for all trackers
type Config struct {
	// BaseDelay is the delay between requests to avoid rate limiting
	BaseDelay time.Duration

	// MaxRetries is the maximum number of retries per store
	MaxRetries int

	// Timeout is the HTTP request timeout
	Timeout time.Duration
}

// DefaultConfig returns sensible defaults
func DefaultConfig() Config {
	return Config{
		BaseDelay:  250 * time.Millisecond,
		MaxRetries: 5,
		Timeout:    30 * time.Second,
	}
}

var (
	productNames = strings.NewReplacer(
		"Blantons", "Blanton's",
		"EH Taylor", "E.H. Taylor",
		"E H Taylor", "E.H. Taylor",
		"Weller CYPB", "Weller C.Y.P.B.",
		"Weller Cypb", "Weller C.Y.P.B.",
		"Pappy Van Winkle's", "Pappy Van Winkle",
	)
	staggPattern = regexp.MustCompile(`\bStagg Jr\b\.*`)
	yearPattern  = regexp.MustCompile(`(?i)(\d+)\s*-?\s*(y|yr|year)\b`)
	sizePattern  = regexp.MustCompile(`(?i)(\d+)\s*ml\b`)
)

// NormalizeProductName standardizes brand names, ages and bottle sizes.
func NormalizeProductName(name string) string {
	name = productNames.Replace(strings.Join(strings.Fields(name), " "))
	name = staggPattern.ReplaceAllString(name, "Stagg Jr.")
	name = yearPattern.ReplaceAllString(name, "$1 Year")
	return sizePattern.ReplaceAllString(name, "$1 ml")
}
