# Cask Watch Architecture

## Overview

The bourbon tracker has been refactored into a modular, extensible architecture that supports multiple states and counties, each with their own inventory APIs.

## Project Structure

```
bourbontracker/
├── cmd/
│   ├── tracker/
│   │   └── main.go          # Main entry point - orchestrates all trackers
│   └── nc-scraper/
│       └── main.go          # NC warehouse catalog scraper
├── pkg/
│   ├── tracker/
│   │   └── tracker.go       # Common tracker interface and types
│   ├── va/
│   │   └── abc/
│   │       └── tracker.go   # Virginia ABC implementation
│   └── nc/
│       └── wake/
│           └── tracker.go   # Wake County, NC implementation
├── stores                   # VA ABC store list
├── products.json            # Product codes to track
├── inventory-va.json        # VA output from tracker
├── inventory-nc.json        # NC output from tracker
└── index.html               # Google Maps visualization
```

## Core Interface

All trackers implement the `tracker.Tracker` interface:

```go
type Tracker interface {
    Name() string                          // e.g., "VA ABC", "NC Wake County"
    Track() ([]InventoryItem, error)       // Query inventory
    ProductCodes() []string                // Product IDs to search
    StoreCount() int                       // Number of locations
}
```

## Inventory Item Format

All trackers output to a common format:

```go
type InventoryItem struct {
    Timestamp   time.Time  `json:"@timestamp"`
    ProductName string     `json:"bt.productName"`
    ProductID   string     `json:"bt.productId"`
    Location    Location   `json:"geo.location"`
    Quantity    int        `json:"bt.quantity"`
    StoreID     string     `json:"bt.storeId"`
    StoreURL    string     `json:"bt.storeurl"`
    State       string     `json:"bt.state"`    // VA, NC, etc.
    County      string     `json:"bt.county"`   // For NC counties
}
```

## State/County Implementations

### Virginia ABC (`pkg/va/abc`)

**API:** REST API at `https://www.abc.virginia.gov/webapi/inventory/mystore`

**Features:**
- Centralized statewide inventory system
- 380 stores in the bundled Virginia list
- Product code-based search
- Per-store inventory quantities
- Geographic coordinates for each store

**Implementation:**
- HTTP requests with User-Agent headers
- 250ms rate limiting between requests
- Exponential backoff for failed requests
- Reject an incomplete refresh after five failed attempts. Skip a retired store only when the API explicitly confirms its ID.

### Wake County, NC (`pkg/nc/wake`)

**Status:** ✅ Implemented

**Website:** https://wakeabc.com/search-results

**Implementation:**
- HTML parsing using goquery library
- Searches by NC product code and validates the matching PLU in the returned HTML.
- Resolves addresses using the checked-in coordinates for 27 known Wake County stores. The UI lists stores with missing coordinates without placing a marker at zero latitude and longitude.
- Reuses positive stock for up to 24 hours for Listed products and one hour for other listings. A new code or changed listing type forces a lookup at the next refresh.
- Runs up to three lookups concurrently. Each worker waits one second before a new code. Temporary network errors and HTTP 408, 429, 500, 502, 503 and 504 get up to two retries after two and four seconds. A 429 or a longer `Retry-After` pauses all workers. If the requested delay exceeds a lookup's two-minute budget, the refresh stops and preserves the previous snapshot.
- Replaces old stock on a confirmed sellout or explicit no-match response. Unrecognized responses fail the refresh.

### Future Counties

Additional NC counties can be added under `pkg/nc/<county>/`:
- Durham County
- Orange County
- Chatham County
- etc.

Each county may have completely different inventory systems.

## Running Trackers

### Command Line Flags

```bash
./tracker \
  -va              # Enable VA ABC (default: true)
  -wake            # Enable Wake County NC (default: false)
  -stores FILE     # VA ABC stores file (default: "stores")
  -products FILE   # VA products file (default: "products.json")
  -nc-products FILE # NC products file (default: "nc-products.json")
  -output-va FILE  # VA output JSON (default: "inventory-va.json")
  -output-nc FILE  # NC output JSON (default: "inventory-nc.json")
```

### Examples

**Virginia only (default):**
```bash
./tracker
```

**Virginia + Wake County:**
```bash
./tracker -va -wake
```

**Wake County only:**
```bash
./tracker -va=false -wake
```

## Adding a New Tracker

1. **Create package directory:**
   ```bash
   mkdir -p pkg/<state>/<county or region>
   ```

2. **Implement the interface:**
   ```go
   package yourtracker

   import "github.com/jeffspahr/bourbontracker/pkg/tracker"

   type Tracker struct {
       config tracker.Config
       // Add fields for your specific implementation
   }

   func New(...) (*Tracker, error) { ... }
   func (t *Tracker) Name() string { ... }
   func (t *Tracker) Track() ([]tracker.InventoryItem, error) { ... }
   func (t *Tracker) ProductCodes() []string { ... }
   func (t *Tracker) StoreCount() int { ... }
   ```

3. **Register in main.go:**
   ```go
   // Add flag
   enableYourTracker = flag.Bool("yourtracker", false, "Enable your tracker")

   // Add initialization
   if *enableYourTracker {
       t, err := yourtracker.New(...)
       trackers = append(trackers, t)
   }
   ```

4. **Test:**
   ```bash
   go build -o tracker ./cmd/tracker
   ./tracker -yourtracker
   ```

## Design Principles

1. **Modularity:** Each state/county is independent
2. **Common Interface:** All trackers produce the same output format
3. **Extensibility:** Easy to add new regions
4. **Flexibility:** Each tracker can use different APIs/methods
5. **Snapshot integrity:** An incomplete tracker run stops publication of the new regional snapshots
6. **Backward Compatibility:** Maintains the current inventory JSON schema

## Rate Limiting & Best Practices

### Common Configuration

```go
type Config struct {
    BaseDelay  time.Duration  // Delay between requests (250ms)
    MaxRetries int            // Max retries per store (5)
    Timeout    time.Duration  // HTTP timeout (30s)
}
```

### Guidelines

- **Respect APIs:** Always add delays between requests
- **User-Agent:** Use browser-like headers to avoid blocking
- **Retry Logic:** Implement exponential backoff
- **Error Handling:** Reject incomplete snapshots and keep the previous inventory files
- **Logging:** Output progress to stderr, results to stdout

## Deployment Pipeline

### Inventory refresh

1. Scheduled runs start every six hours. Manual runs share a queue with scheduled runs on the same branch. The workflow restores one successful `main` artifact for the Wake inventory cache and NC catalog.
2. The NC scraper reads the detailed [warehouse table](https://abc2.nc.gov/StoresBoards/Stocks). The preparation script combines previously stocked codes, the bundled `nc-products.json`, the last successful `nc-catalog.json` and the new report, in that order. Later sources override metadata by five-digit NC code. An absent listing or zero warehouse cases cannot establish that Wake stores sold out.
3. A failed, malformed or unusually short report (under 80% of the bundled code count) produces a warning. The tracker continues with known products. A damaged saved catalog stops the run to avoid silently losing coverage. The tracker uses the merged `nc-catalog.json` to check Wake stores. Failed store lookups still prevent publication.
4. Each successful run archives `inventory-va.json`, `inventory-nc.json` and `nc-catalog.json` together for the next refresh.

### Frontend deployment

With the [private stock publisher](cloudflare/DEPLOYMENT.md#private-stock-publisher) enabled, a separate job validates a successful pair and publishes it through an authenticated Worker. Once both existing report paths are served from R2, `CASK_WATCH_R2_WEB=true` decouples stock changes from Pages. Frontend pushes and manual releases deploy static assets only. The fallback Pages workflow below applies when that variable is unset.

R2 stores a version of each report under its refresh number. The publisher verifies lossless gzip compression when it reduces the payload. Original JSON hashes identify a complete pair regardless of storage encoding. A new client can read a single version without downloading or replaying earlier reports.

1. Publishes after a successful inventory refresh on `main`, a frontend change on `main`, or a manual run on `main`.
2. Serializes deployments and reads the current frontend and latest successful `main` inventory after entering the queue. Both regions must come from one snapshot at least as recent as the triggering refresh. Missing or invalid files stop publication.
3. Injects the Google Maps API key into `index.html`
4. Publishes only the staged static assets and both regional snapshots to [Cloudflare Pages](cloudflare/DEPLOYMENT.md). The catalog stays in the refresh artifact.

**Key Files**:
- `.github/workflows/inventory-refresh.yml`: Inventory refresh workflow
- `.github/workflows/publish-stock.yml`: Paired report publishing using GitHub OIDC
- `scripts/prepare-inventory.sh` restores the cache and builds the catalog. Run `bash test/prepare-inventory.sh` with jq to test it offline.
- `.github/workflows/deploy-cloudflare.yml`: Frontend deploy workflow
- `scripts/stage-inventory.sh` checks the snapshot number and both regional files before staging them. Run `bash test/stage-inventory.sh` with jq to test it offline.
- `.github/workflows/main.yml`: Docker build/test CI pipeline

## Output Format

Trackers write to separate files (`inventory-va.json` and `inventory-nc.json` by default). Each file uses the same schema:

```json
[
  {
    "@timestamp": "2025-12-13T10:00:00Z",
    "bt.productName": "Pappy Van Winkle 23yr",
    "bt.productId": "021030",
    "geo.location": {"lat": 37.5407, "lon": -77.4364},
    "bt.quantity": 2,
    "bt.storeId": "42",
    "bt.storeurl": "https://...",
    "bt.state": "VA",
    "bt.county": ""
  },
  {
    "@timestamp": "2025-12-13T10:05:00Z",
    "bt.productName": "Blanton's Single Barrel",
    "bt.productId": "000485",
    "geo.location": {"lat": 35.7796, "lon": -78.6382},
    "bt.quantity": 5,
    "bt.storeId": "wake-001",
    "bt.storeurl": "https://wakeabc.com/...",
    "bt.state": "NC",
    "bt.county": "Wake"
  }
]
```

## Future Enhancements

- Configuration file (YAML/JSON) for enabling trackers
- Parallel tracker execution for faster runs
- Database storage for historical tracking
- API server mode for real-time queries
- Webhook notifications for new inventory
- Product name normalization across different systems
