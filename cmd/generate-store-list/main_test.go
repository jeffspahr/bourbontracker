package main

import "testing"

func TestCheckStore(t *testing.T) {
	for _, tc := range []struct {
		status       int
		body         string
		active, fail bool
	}{
		{200, `{"products":[{"productId":"018006","storeInfo":{"storeId":32}}]}`, true, false},
		{400, "No Store exists for store number '032'", false, false},
		{400, "No Store exists for store number '033'", false, true},
		{200, `{"products":[{"productId":"018006","storeInfo":{"storeId":33}}]}`, false, true},
		{200, "<html>Maintenance</html>", false, true},
		{429, "unavailable", false, true},
	} {
		active, err := checkStore(32, tc.status, []byte(tc.body))
		if active != tc.active || (err != nil) != tc.fail {
			t.Errorf("unexpected response to %s: %t %v", tc.body, active, err)
		}
	}
}
