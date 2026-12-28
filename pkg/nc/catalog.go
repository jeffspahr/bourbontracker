// Package nc contains the shared statewide product catalog used by local ABC boards.
package nc

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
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

// DisplayName includes the bottle size to distinguish PLUs for the same brand.
func (product Product) DisplayName() string {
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
