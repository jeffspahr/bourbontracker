package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRegionalBaseline(t *testing.T) {
	baseline := filepath.Join(t.TempDir(), "previous.json")
	current := "../../test/new-inventory-nc.json"
	for _, tc := range []struct {
		data  string
		valid bool
	}{
		{"", false}, {"null", false}, {"bad", false}, {"[{}]", false}, {"[]", true},
	} {
		if tc.data != "" {
			if err := os.WriteFile(baseline, []byte(tc.data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		_, items := regionPair("NC", baseline, current)
		if (len(items) > 0) != tc.valid {
			t.Fatalf("wrong comparison for previous=%q, got %d items", tc.data, len(items))
		}
	}
	if _, items := regionPair("VA", baseline, current); len(items) != 0 {
		t.Error("accepted NC data for VA")
	}
}
