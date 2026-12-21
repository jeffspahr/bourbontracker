package main

import (
	"strings"
	"testing"
)

const stockHeader = `<table><thead><tr><th>NC Code</th><th>Brand Name</th><th>Listing Type</th>
<th>Total Available</th><th>Size</th><th>Cases Per Pallet</th><th>Supplier</th></tr></thead><tbody>`

const stockRow = `<tr><td>00026</td><td>Example</td><td>Listed</td>
<td>1,234</td><td>.75L</td><td>0</td><td>Distributor</td></tr>`

func report(rows string) string { return stockHeader + rows + "</tbody></table>" }

func TestParseStockPage(t *testing.T) {
	// The state publishes the same products twice. Only the detailed table has listings.
	summary := `<table><thead><tr><th>NC Code</th><th>Brand Name</th><th>Total Available</th></tr></thead>
	<tbody><tr><td>00026</td><td>Example</td><td>1,234</td></tr></tbody></table>`
	empty := strings.NewReplacer("00026", "66810", "1,234", "0", "Listed", "Allocation").Replace(stockRow)
	got, err := parseStockPage(summary + report(stockRow+empty))
	if err != nil || len(got) != 2 || got[0].NCCode != "00026" || got[0].Available != 1234 ||
		got[1].ListingType != "Allocation" || got[1].Available != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestParseStockPageRejectsPartialReports(t *testing.T) {
	other := strings.Replace(stockRow, "00026", "00027", 1)
	for name, page := range map[string]string{
		"maintenance":  "<html>maintenance</html>",
		"empty":        report(""),
		"two reports":  report(stockRow) + report(other),
		"column drift": strings.Replace(report(stockRow), "Listing Type", "Supplier", 1),
		"duplicate":    report(stockRow + stockRow),
		"short row":    report(stockRow + "<tr><td>00027</td></tr>"),
		"extra cell":   report(stockRow + strings.Replace(other, "</tr>", "<td>extra</td></tr>", 1)),
		"bad id":       report(stockRow + strings.Replace(other, "00027", "27", 1)),
		"blank name":   report(stockRow + strings.Replace(other, "Example", " ", 1)),
		"bad listing":  report(stockRow + strings.Replace(other, "Listed", "unknown", 1)),
		"bad quantity": report(stockRow + strings.Replace(other, "1,234", "N/A", 1)),
		"bad grouping": report(stockRow + strings.Replace(other, "1,234", "1,2", 1)),
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := parseStockPage(page); err == nil || got != nil {
				t.Fatalf("invalid report accepted: %v, %v", got, err)
			}
		})
	}
}
