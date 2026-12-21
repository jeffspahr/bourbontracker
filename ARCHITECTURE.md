# Cask Watch Architecture

## Overview

The bourbon tracker has been refactored into a modular, extensible architecture that supports multiple states and counties, each with their own inventory APIs.

## Project Structure

```
bourbontracker/
├── cmd/
│   ├── tracker/
│   │   └── main.go          # Main entry point - orchestrates all trackers
│   └── alerter/
│       └── main.go          # Alerting CLI for inventory changes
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
- Checks stores sequentially with a 250 ms gap between stores. Each store gets up to five total attempts within two minutes. Backoff resets for each store and starts at one second, doubling on each retry.
- Permanent failures end the scan immediately. Skip a retired store only when the API explicitly confirms its ID. An all-retired result fails the scan.

### Wake County, NC (`pkg/nc/wake`)

**Status:** ✅ Implemented

**Website:** https://wakeabc.com/search-results

**Implementation:**
- HTML parsing using goquery library
- Searches by NC product code and validates the matching PLU in the returned HTML.
- Resolves addresses using the checked-in coordinates for 27 known Wake County stores. The UI lists stores with missing coordinates without placing a marker at zero latitude and longitude.
- Reuses positive stock for up to 24 hours for Listed products and one hour for other listings. A new code or changed listing type forces a lookup at the next refresh.
- Reuses confirmed empty Listed results for eight hours from scan start. Only a complete scan can record these observations. The separate `inventory-nc.json.empty` file maps codes to timestamps and never contributes inventory rows or alert baselines. Cache hits keep their original times. Stock rows, listing changes and invalid timestamps override empty observations.
- Runs up to three lookups concurrently. A shared gate spaces all starts at least 750 ms apart, including retries. Each 429 doubles the interval up to three seconds. Every ten consecutive successful responses after cooldown halve it back toward 750 ms. Waiting workers recheck extensions before starting.
- Each product gets up to three attempts in two minutes. The first retry waits at least two seconds and the second waits at least four. A 429 or a server-requested delay pauses the entire scan.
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
    MaxRetries int            // Max total attempts per Virginia store (5)
    Timeout    time.Duration  // HTTP timeout (30s)
}
```

### Guidelines

- **Respect APIs:** Always add delays between requests
- **User-Agent:** Use browser-like headers to avoid blocking
- Both regions retry transient network failures and HTTP 408, 429, 500, 502, 503 and 504. A longer `Retry-After` in seconds or HTTP-date form takes precedence over exponential backoff. If the delay exhausts the lookup budget, the refresh fails without sending an early retry.
- The CLI reports requests including retries, retry count, HTTP 429 and 503 counts, cooldown and elapsed time per region. Cooldown counts the time spent paused for a 429 or a server delay. Overlapping pauses count once. Ordinary pacing and local retry backoff without a server delay are excluded.
- **Error Handling:** Reject incomplete snapshots and keep the previous inventory files
- **Logging:** Output progress to stderr, results to stdout

## Deployment Pipeline

### Inventory refresh

1. Scheduled runs start every six hours. Live scans run only on `main`, where manual and scheduled runs share a queue. The workflow restores one successful `main` artifact for caching and alert comparisons. Independent local runs and the optional Kubernetes CronJob do not participate in this queue. The CronJob forbids overlapping its own runs.
2. The NC scraper reads the detailed [warehouse table](https://abc2.nc.gov/StoresBoards/Stocks). The preparation script combines previously stocked codes, the bundled `nc-products.json`, the last successful `nc-catalog.json` and the new report, in that order. Later sources override metadata by five-digit NC code. An absent listing or zero warehouse cases cannot establish that Wake stores sold out.
3. A failed, malformed or unusually short report (under 80% of the bundled code count) produces a warning. The tracker continues with known products. A damaged saved catalog stops the run to avoid silently losing coverage. The tracker uses the merged `nc-active.json` to check Wake stores. Failed store lookups still prevent publication.
4. On `main`, when a valid warehouse report first expands coverage, the alerter uses `-baseline-nc-products nc-products.json` to suppress initial arrivals for codes outside the bundled catalog and prior NC inventory. Existing restocks, increases and Virginia alerts still use subscriber preferences. A failed report or one that adds no codes leaves this protection in place for the next attempt.
5. Each successful run archives `inventory-va.json`, `inventory-nc.json` and the optional `inventory-nc.json.empty` cache together. After the first expansion, the archive also includes `nc-catalog.json`, even during later warehouse outages. Its presence in the previous snapshot enables regular alerts for subsequent releases.

### Frontend deployment

1. Publishes after a successful inventory refresh on `main`, a frontend change on `main`, or a manual run on `main`.
2. Serializes deployments and reads the current frontend and latest successful `main` inventory after entering the queue. Both regions must come from one snapshot at least as recent as the triggering refresh. Missing or invalid files stop publication.
3. Injects the Google Maps API key into `index.html`
4. Publishes only the staged static assets and both regional snapshots to [Cloudflare Pages](cloudflare/DEPLOYMENT.md). The catalog and empty-result cache stay in the refresh artifact.

**Key Files**:
- `.github/workflows/inventory-refresh.yml`: Inventory refresh + alerts workflow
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
