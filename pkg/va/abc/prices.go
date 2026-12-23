package abc

import "time"

// The store inventory endpoint has no price. Match Virginia ABC's published
// per-bottle prices by exact product code, including the leading zeros.
// Keep the source URL and catalog month with each observation.
type catalogPrice struct {
	cents int
	month string
}

var catalogPrices = map[string]catalogPrice{
	"016834": {59999, "2026-10"}, // https://www.abc.virginia.gov/products/bourbon/blade-and-bow-22-year-bourbon
	"016841": {14999, "2026-12"}, // https://www.abc.virginia.gov/products/ship-to-store/blantons-gold-edition-bourbon
	"016850": {8299, "2026-12"},  // https://www.abc.virginia.gov/products/bourbon/blantons-single-barrel-bourbon
	"017756": {15499, "2026-12"}, // https://www.abc.virginia.gov/products/bourbon/eagle-rare-17-year-kentucky-straight-bourbon
	"018006": {2899, "2026-12"},  // https://www.abc.virginia.gov/products/all-products/buffalo-trace-bourbon
	"018416": {15499, "2026-12"}, // https://www.abc.virginia.gov/products/bourbon/george-t-stagg-bourbon
	"019872": {11999, "2026-12"}, // https://www.abc.virginia.gov/products/bourbon/michters-toasted-barrel-finish-bourbon
	"020140": {16999, "2026-12"}, // https://www.abc.virginia.gov/products/bourbon/old-rip-van-winkle-bourbon-10-year?productSize=0
	"020150": {29999, "2026-12"}, // https://www.abc.virginia.gov/products/bourbon/pappy-van-winkle-family-reserve-bourbon-15-year
	"021030": {49999, "2026-12"}, // https://www.abc.virginia.gov/products/bourbon/pappy-van-winkle-family-reserve-bourbon-23-year?productSize=0
	"021600": {8499, "2026-12"},  // https://www.abc.virginia.gov/products/bourbon/e-h-taylor-jr-barrel-proof-bourbon
	"021602": {5499, "2026-12"},  // https://www.abc.virginia.gov/products/bourbon/e-h-taylor-jr-small-batch-whiskey
	"021986": {2899, "2026-12"},  // https://www.abc.virginia.gov/products/bourbon/w-l-weller-special-reserve-bourbon?productSize=0
	"022046": {5999, "2026-12"},  // https://www.abc.virginia.gov/products/bourbon/weller-single-barrel?productSize=0
	"022086": {15499, "2026-12"}, // https://www.abc.virginia.gov/products/bourbon/william-larue-weller-bourbon?productSize=0
}

// Keep a dated list price for at most three calendar months including its
// publication month. Do not perpetuate stale prices on fresh stock updates.
func priceFor(code string, now time.Time) catalogPrice {
	price, ok := catalogPrices[code]
	if !ok {
		return catalogPrice{}
	}
	start, err := time.Parse("2006-01", price.month)
	if err != nil || now.Before(start) || !now.Before(start.AddDate(0, 3, 0)) {
		return catalogPrice{}
	}
	return price
}
