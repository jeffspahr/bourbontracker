package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jeffspahr/bourbontracker/pkg/tracker"
	"github.com/jeffspahr/bourbontracker/pkg/va/abc"
)

func main() {
	var stores []string

	// Add rate limiting to avoid API blocking
	baseDelay := 250 * time.Millisecond

	fmt.Println("Scanning for valid Virginia ABC store numbers (0-499)...")

	client := &http.Client{Timeout: 30 * time.Second}
	for i := 0; i < 500; i++ {
		// Sleep before each request except the first
		if i > 0 {
			time.Sleep(baseDelay)
		}

		req, err := http.NewRequest("GET", "https://www.abc.virginia.gov/webapi/inventory/mystore", nil)
		if err != nil {
			log.Fatal(err)
		}
		req.Header.Add("Content-type", "application/json")
		req.Header.Add("Accept", "application/json")
		req.Header.Add("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
		req.Header.Add("Referer", "https://www.abc.virginia.gov/")
		q := req.URL.Query()
		q.Add("storeNumbers", strconv.Itoa(i))
		q.Add("productCodes", "018006") // Sample product code
		req.URL.RawQuery = q.Encode()

		resp, err := client.Do(req)
		if err != nil {
			log.Fatal(err)
		}

		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			log.Fatal(err)
		}
		valid, err := checkStore(i, resp.StatusCode, body)
		if err != nil {
			log.Fatal(err)
		}
		if valid {
			stores = append(stores, strconv.Itoa(i))
			fmt.Printf("✓ Store %d is valid (%d/%d)\n", i, len(stores), i+1)
		} else if i%50 == 0 {
			// Show progress every 50 stores
			fmt.Printf("  Scanned %d/%d stores, found %d valid...\n", i+1, 500, len(stores))
		}
	}
	fmt.Printf("\n✅ Scan complete! Found %d valid stores out of 500\n", len(stores))
	if len(stores) == 0 {
		log.Fatal("No active stores found, keeping the previous store list")
	}
	if err := tracker.WriteSnapshot("stores", []byte(strings.Join(stores, "\n")+"\n")); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("✅ Successfully wrote %d store numbers to 'stores' file\n", len(stores))
}

// Only a confirmed nonexistent store can be omitted. A transient failure or
// an HTML response must not replace the working list with incomplete data.
func checkStore(id, status int, body []byte) (bool, error) {
	if abc.IsNonexistentStore(status, body, strconv.Itoa(id)) {
		return false, nil
	}
	var result struct {
		Products []struct {
			ProductID string `json:"productId"`
			StoreInfo struct {
				StoreID int `json:"storeId"`
			} `json:"storeInfo"`
		} `json:"products"`
	}
	if status != http.StatusOK || json.Unmarshal(body, &result) != nil || len(result.Products) != 1 ||
		result.Products[0].ProductID != "018006" || result.Products[0].StoreInfo.StoreID != id {
		return false, fmt.Errorf("could not verify store %d (HTTP %d), keeping the previous store list", id, status)
	}
	return true, nil
}
