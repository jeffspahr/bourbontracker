package durham

import (
	"strings"
	"testing"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
)

// Reduced public page structure. Mobile cards repeat the table, and the
// board includes the two MXB locations in its advertised bottle count.
const inStock = `<div id="main">
<section><div><h1>Buffalo Trace 1L</h1>
<p><span>PLU <span>18366</span></span><span>·</span><span>1.00L</span></p>
<div>$33.95</div></div></section>
<section><div><p>Available at <span>3</span> of <span>3</span> stores
<span>·</span> <span>326</span> bottles total</p></div></section>
<section><h2>Store Availability</h2>
<table><thead><tr><th>Store</th><th>Address</th><th>Phone</th><th>Hours</th><th>Availability</th><th>Directions</th></tr></thead>
<tbody>
<tr data-in-stock="true"><td><a href="/stores/7">#7</a></td>
<td><div>1517 Glenn School Rd, Suite #8</div><div><span>Durham</span>, <span>NC</span> <span>27704</span></div></td>
<td></td><td></td><td><span>In Stock (<span>4</span>)</span></td><td></td></tr>
<tr data-in-stock="true"><td><a href="/stores/10">#10</a><span aria-label="Mixed Beverage">MXB</span></td>
<td><div>5608 Hwy 55</div><div>Durham, NC 27713</div></td>
<td></td><td></td><td><span>In Stock (<span>159</span>)</span></td><td></td></tr>
<tr data-in-stock="true"><td><a href="/stores/11">#11</a></td>
<td><div>3620 Durham-Chapel Hill Blvd</div><div>Durham, NC 27707</div></td>
<td></td><td></td><td><span>In Stock (<span>163</span>)</span></td><td></td></tr>
</tbody></table>
<div data-in-stock="true"><a href="/stores/7">Store #7</a>In Stock (4)</div>
</section></div>`

const outOfStock = `<div id="main">
<section><h1>Woodford Baccarat</h1><p><span>PLU <span>20195</span></span></p></section>
<section><p>Not currently stocked at any retail location.</p></section>
<section><h2>Not currently stocked</h2></section></div>`

const missing = `<div id="main"><h1>Product Not Found</h1>
<p>We couldn't find product <span>#17601</span>.</p></div>`

func TestRetailStock(t *testing.T) {
	product := nc.Product{NCCode: "18366", BrandName: "Buffalo Trace KY Straight Bourbon", ListingType: "Allocation"}
	items, err := parseProduct(product, 200, strings.NewReader(inStock))
	if err != nil || len(items) != 3 {
		t.Fatalf("got %+v, %v", items, err)
	}
	item := items[0]
	if item.ProductID != "18366" || item.ProductName != product.BrandName || item.ListingType != "Allocation" ||
		item.State != "NC" || item.Board != "Durham" || item.County != "Durham" || item.StoreID != "durham-store-7" ||
		item.StoreAddress != "1517 Glenn School Rd, Suite #8, Durham, NC 27704" ||
		item.StoreURL != "https://www.durhamabc.com/stores/7" || item.Timestamp.IsZero() ||
		item.Location.Latitude != 36.0271 || item.Location.Longitude != -78.8423 ||
		item.Quantity != 4 || item.PriceCents != 3395 || item.MixedUse {
		t.Fatalf("wrong stock row: %+v", item)
	}
	if !items[1].MixedUse || items[1].StoreID != "durham-store-10" || items[1].Quantity != 159 ||
		!items[2].MixedUse || items[2].StoreID != "durham-store-11" || items[2].Quantity != 163 {
		t.Fatalf("wrong mixed-use rows: %+v", items[1:])
	}
}

func TestVerifiedEmptyStock(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
		body   string
	}{
		{"20195", 200, outOfStock},
		{"17601", 404, missing},
		{"00026", 404, strings.Replace(missing, "17601", "26", 1)},
	} {
		items, err := parseProduct(nc.Product{NCCode: tc.code}, tc.status, strings.NewReader(tc.body))
		if err != nil || len(items) != 0 {
			t.Errorf("PLU %s: got %+v, %v", tc.code, items, err)
		}
	}
}

func TestRejectIncompleteStock(t *testing.T) {
	for name, body := range map[string]string{
		"wrong product":      strings.Replace(inStock, "18366", "18367", 1),
		"wrong store":        strings.Replace(inStock, "/stores/7", "/stores/9", 1),
		"new MXB store":      strings.Replace(inStock, "#7</a>", `#7</a><span aria-label="Mixed Beverage">MXB</span>`, 1),
		"relocated store":    strings.Replace(inStock, "1517", "1518", 1),
		"duplicate store":    strings.Replace(inStock, "/stores/10", "/stores/7", 1),
		"bad quantity":       strings.Replace(inStock, ">4<", ">-4<", 1),
		"conflicting status": strings.Replace(inStock, `data-in-stock="true"`, `data-in-stock="false"`, 1),
		"incorrect total":    strings.Replace(inStock, "326", "4", 1),
		"missing row":        strings.Replace(inStock, "of <span>3", "of <span>4", 1),
		"truncated page":     strings.Split(inStock, "</tr>")[0],
		"empty with stock":   strings.NewReplacer("20195", "18366", "</h2>", "</h2><table></table>").Replace(outOfStock),
		"block page":         "<h1>Try later</h1>",
		"oversized page":     inStock + strings.Repeat(" ", 1<<20),
	} {
		t.Run(name, func(t *testing.T) {
			items, err := parseProduct(nc.Product{NCCode: "18366"}, 200, strings.NewReader(body))
			if err == nil || items != nil {
				t.Fatalf("accepted incomplete results %+v", items)
			}
		})
	}
	for _, body := range []string{"<h1>404</h1>", missing, inStock} {
		if _, err := parseProduct(nc.Product{NCCode: "18366"}, 404, strings.NewReader(body)); err == nil {
			t.Error("accepted generic or mismatched 404")
		}
	}
}

func TestSameBrandSizes(t *testing.T) {
	for size, want := range map[string]string{".75L": "750 ml", "1.00L": "1 L", "700ML": "700 ml"} {
		if got := productName(nc.Product{BrandName: "Bourbon", Size: size}); got != "Bourbon "+want {
			t.Fatal(size, got)
		}
	}
}
