package nc

import "testing"

func TestSameBrandSizes(t *testing.T) {
	for size, want := range map[string]string{".75L": "750 ml", "1.00L": "1 L", "700ML": "700 ml"} {
		if got := (Product{BrandName: "Bourbon", Size: size}).DisplayName(); got != "Bourbon "+want {
			t.Fatal(size, got)
		}
	}
}
