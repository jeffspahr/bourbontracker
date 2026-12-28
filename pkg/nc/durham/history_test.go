package durham

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffspahr/bourbontracker/pkg/nc"
)

func TestHistoryIncludesOnlyNewVerifiedObservations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "durham-history.jsonl")
	tr := testTracker(t)
	zero := strings.NewReplacer(
		"at <span>3", "at <span>2", ">326<", ">322<",
		`data-in-stock="true"><td><a href="/stores/7"`, `data-in-stock="false"><td><a href="/stores/7"`,
		"In Stock (<span>4</span>)", "Out of Stock",
	).Replace(inStock)
	fail := false
	tr.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		status, body := 200, zero
		switch r.URL.Path {
		case "/products/00026":
			status, body = 404, strings.Replace(missing, "17601", "26", 1)
		case "/products/20195":
			body = outOfStock
			if fail {
				status = 403
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	rows, err := tr.Track()
	if err != nil || len(rows) != 2 || rows[0].Quantity == 0 {
		t.Fatalf("public stock should omit zeros: %v, %v", rows, err)
	}
	save := func() []byte {
		t.Helper()
		if err := tr.SaveHistory(dir); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	first := save()
	decoder := json.NewDecoder(bytes.NewReader(first))
	for i, want := range []string{"not_listed", "stocked", "out_of_stock"} {
		var o nc.Observation
		if err := decoder.Decode(&o); err != nil || o.Status != want || o.Board != "Durham" || o.ObservedAt.IsZero() {
			t.Fatal(i, o, err)
		}
		if i == 1 {
			if len(o.Stores) != 3 || o.Stores[0].ID != "durham-store-7" || o.Stores[0].Quantity != 0 || !o.Stores[1].MixedUse ||
				o.Stores[1].Quantity != 159 || o.PriceCents != 3395 || !o.ObservedAt.Equal(rows[0].Timestamp) {
				t.Fatalf("lost actual quantities, metadata or observation time: %+v", o)
			}
		} else if len(o.Stores) != 0 {
			t.Fatal("invented per-store counts", o)
		}
	}
	tr.SetProductsToTrack(nil)
	if _, err := tr.Track(); err != nil || !bytes.Equal(save(), first) {
		t.Fatal("added observations for cache hits", err)
	}
	tr.SetProductsToTrack([]string{"00026", "20195"})
	fail = true
	if _, err := tr.Track(); err == nil || !bytes.Equal(save(), first) {
		t.Fatal("partially recorded failed scan", err)
	}
	fail = false
	if _, err := tr.Track(); err != nil {
		t.Fatal(err)
	}
	if next := save(); !bytes.HasPrefix(next, first) || bytes.Count(next, []byte{'\n'}) != 5 {
		t.Fatal("a new successful check must append even when availability is unchanged")
	}
}
