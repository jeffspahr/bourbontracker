// Package nc contains the shared statewide product catalog used by local ABC boards.
package nc

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var codePattern = regexp.MustCompile(`^[0-9]{5}$`)

// Product represents a product from NC ABC warehouse
type Product struct {
	NCCode      string `json:"nc_code"`
	BrandName   string `json:"brand_name"`
	ListingType string `json:"listing_type"`
	Size        string `json:"size"`
	Available   int    `json:"total_available"`
	Supplier    string `json:"supplier,omitempty"`
}

// ReadCatalog indexes tracked products, including codes with no current stock.
func ReadCatalog(productsFile string) (map[string]Product, error) {
	data, err := os.ReadFile(productsFile)
	if err != nil {
		return nil, fmt.Errorf("failed to open products file: %w", err)
	}

	var productList []Product
	if err := json.Unmarshal(data, &productList); err != nil {
		return nil, fmt.Errorf("failed to parse products file: %w", err)
	}

	// Create map for quick lookup
	products := make(map[string]Product)
	for _, p := range productList {
		if _, duplicate := products[p.NCCode]; duplicate || !codePattern.MatchString(p.NCCode) || strings.TrimSpace(p.BrandName) == "" {
			return nil, fmt.Errorf("invalid or duplicate NC product %q", p.NCCode)
		}
		products[p.NCCode] = p
	}

	if len(products) == 0 {
		return nil, fmt.Errorf("empty NC product catalog")
	}
	return products, nil
}
