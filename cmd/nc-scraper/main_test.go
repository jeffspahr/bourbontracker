package main

import "testing"

func TestParseStockPage(t *testing.T) {
	for _, page := range []string{"<html>maintenance</html>", "<table><tbody></tbody></table>"} {
		if _, err := parseStockPage(page); err == nil {
			t.Errorf("unrecognized page produced a valid catalog")
		}
	}
	got, err := parseStockPage(`<table><tbody><tr><td>00026</td><td>Example</td><td>Listed</td>
	<td>1,234</td><td>.75L</td><td>0</td><td>Distributor</td></tr></tbody></table>`)
	if err != nil || len(got) != 1 || got[0].NCCode != "00026" || got[0].Available != 1234 {
		t.Fatalf("got %v, %v", got, err)
	}
}
