package tracker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeProductName(t *testing.T) {
	for input, want := range map[string]string{
		"Pappy Van Winkle Family Reserve 23yr": "Pappy Van Winkle Family Reserve 23 Year",
		"Old Rip Van Winkle 10yr":              "Old Rip Van Winkle 10 Year",
		"Pappy Van Winkle's 20-Year":           "Pappy Van Winkle 20 Year",
		"Van Winkle Special Reserve 12yr":      "Van Winkle Special Reserve 12 Year",
		"Stagg Jr.":                            "Stagg Jr.",
		"Stagg Jr 750ML":                       "Stagg Jr. 750 ml",
		"   Blantons  375ml ":                  "Blanton's 375 ml",
		"E H Taylor 10 Yr":                     "E.H. Taylor 10 Year",
		"Weller CYPB":                          "Weller C.Y.P.B.",
	} {
		got := NormalizeProductName(input)
		if got != want || NormalizeProductName(got) != want {
			t.Errorf("normalize %q = %q, then %q, want %q", input, got, NormalizeProductName(got), want)
		}
	}
}

func TestWriteSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stock.json")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteSnapshot(path, []byte("[]")); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) || after.Mode().Perm() != 0600 {
		t.Fatal("must replace atomically while preserving file permissions")
	}
	if rows, err := ReadInventory(path, "VA"); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("expected empty array: %v %v", rows, err)
	}
}

func TestParsePriceCents(t *testing.T) {
	for raw, want := range map[string]int{
		"39.95 USD": 3995, " $1,099.90 ": 109990, "12": 1200, "1.2": 120, "0.01": 1,
		"0": 0, "-1": 0, "NaN": 0, "12.345": 0, "1,23.00": 0, "": 0,
		"99999999999999": 0, "$39.95 / $42.95": 0, "12 EUR": 0,
	} {
		if got := ParsePriceCents(raw); got != want {
			t.Errorf("ParsePriceCents(%q) = %d, want %d", raw, got, want)
		}
	}
}
