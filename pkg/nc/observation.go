package nc

import "time"

// Observation records a single verified product check. Missing products and
// partial store coverage must never manufacture zero counts.
type Observation struct {
	Board       string       `json:"board"`
	ObservedAt  time.Time    `json:"observedAt"`
	ProductID   string       `json:"productId"`
	ProductName string       `json:"productName"`
	Listing     string       `json:"listing"`
	Status      string       `json:"status"`
	PriceCents  int          `json:"priceCents,omitempty"`
	Stores      []StoreCount `json:"stores,omitempty"`
}

// StoreCount preserves a reported quantity, including an explicit zero.
type StoreCount struct {
	ID       string `json:"id"`
	Quantity int    `json:"quantity"`
	MixedUse bool   `json:"mixedUse,omitempty"`
}
