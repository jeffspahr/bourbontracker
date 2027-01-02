# Cask Watch Architecture

## Overview

Cask Watch publishes one inventory snapshot per state. Multiple independent ABC boards can contribute to the North Carolina snapshot.

## Project Structure

```
bourbontracker/
├── cmd/
│   ├── tracker/
│   │   └── main.go          # Main entry point - orchestrates all trackers
│   └── nc-scraper/
│       └── main.go          # NC warehouse catalog scraper
├── pkg/
│   ├── boardhttp/           # Host limits and access policy
│   ├── tracker/             # Inventory schema, check state and atomic file writes
│   ├── va/
│   │   └── abc/
│   │       └── tracker.go   # Virginia ABC implementation
│   └── nc/
│       ├── catalog.go       # Shared statewide product codes
│       ├── watch.go         # Validation and sequential selection
│       ├── wake/            # Full catalog
│       ├── durham/          # Opt-in watchlist
│       └── newhanover/      # Local records only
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

All trackers use [InventoryItem](pkg/tracker/tracker.go). The fields below illustrate location identity and stock.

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
    County       string    `json:"bt.county"`
    Board        string    `json:"bt.board,omitempty"`
    StoreAddress string    `json:"bt.storeAddress,omitempty"`
    MixedUse     bool      `json:"bt.mixedUse,omitempty"`
    SourceDate   string    `json:"bt.sourceDate,omitempty"`
}
```

A store key combines state, board and store ID. Older Wake rows use the county as the board name. Products share a state and product code across boards. Board labels are excluded from directions. Only Wake rows contribute to Wake shelf history and confidence. See [NC coverage and data sources](docs/nc-boards.md).

## State and board implementations

### Virginia ABC (`pkg/va/abc`)

**API:** REST API at `https://www.abc.virginia.gov/webapi/inventory/mystore`

**Features:**
- Centralized statewide inventory system
- 380 stores in the bundled Virginia list
- Product code-based search
- Reported store quantities. [Limited releases may be hidden](docs/inventory-access.md#virginia).
- Geographic coordinates for each store

**Implementation:**
- Sequential per-store requests through the shared host limiter.
- Exponential backoff for transient failures without a server restriction.
- Reject an incomplete refresh after five failed attempts. Skip a retired store only when the API explicitly confirms its ID.

### Wake County, NC (`pkg/nc/wake`)

**Status:** ✅ Implemented

**Website:** https://wakeabc.com/search-results

**Implementation:**
- HTML parsing using goquery library
- Searches by NC product code and validates the matching PLU in the returned HTML.
- Resolves addresses using the checked-in coordinates for known Wake County addresses. The UI lists stores with missing coordinates without placing a marker at zero latitude and longitude.
- Reuses positive stock and confirmed empty checks for up to 24 hours for Listed products and one hour for other listings. A new code or changed listing type forces a lookup at the next refresh.
- Uses a single lookup at a time. Temporary network errors and HTTP 408, 500, 502, 503 and 504 can get two retries after two and four seconds when the host has issued no restriction.
- Replaces old stock on a confirmed sellout or explicit no-match response. Unrecognized responses fail the refresh.

### Other NC boards

[Durham](pkg/nc/durham) validates a five-digit PLU against a store table and board totals. [New Hanover](pkg/nc/newhanover) validates authorized local search and detail records. Within one CLI call, live boards share a catalog and run in parallel. Cancellation stops further work if any board fails. Each board owns its own stock and empty checks. The final NC file contains only the selected boards and products.

[High Point](cmd/highpoint-import) imports manually observed report rows into a dated ledger. The [release workflow](docs/nc-boards.md#verify-and-publish) keeps that ledger, its latest 15 checks and its positive store counts together in the numbered inventory artifact. Pages verifies both views against the ledger before embedding them and exporting the store history. This path makes no provider requests.

[New Hanover](scripts/new-hanover.cjs) imports supplied CSV observations. Its [original watchlist](reports/new-hanover.json) fixes the first 15 product identities and nine store locations. The refresh copies each unique product check into `new-hanover-history.jsonl` in the numbered inventory artifact. The latest check per code determines what Pages and Stash show. Additional catalog codes are available in the history download. [Capture and rollout](docs/nc-boards.md#new-hanover-imports) require no ABCGo requests from the application.

## Running Trackers

### Command Line Flags

```bash
./tracker \
  -va              # Enable VA ABC (default: true)
  -wake            # Include Wake County (default false)
  -nc-boards LIST  # Comma-separated live boards, e.g. wake,durham
  -nc-watch CODES  # Durham watchlist, up to 24 catalog codes
  -nc-history-dir DIR # Rolling Durham observations in an existing directory
  -newhanover-dir DIR # Authorized local files, no New Hanover polling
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

## Adding a new NC board

1. Confirm automated access, reuse terms, cadence and what the reported quantities measure. Prefer a supported export.
2. Implement a source in `pkg/nc/<board>`. Use `nc.ReadCatalog`, `nc.Watch` and the shared HTTP client for per-code lookups. Validate product identity, positive rows, totals and an explicit empty result. Keep unrecognized responses out of the cache.
3. Register a verified live board in [boards.go](cmd/tracker/boards.go). Keep the default bounded watchlist unless the provider supports a different policy. Add only approved outbound store links to the UI.
4. Test valid and partial responses, two boards sharing a PLU and store ID, empty results and cancellation. Run `go test -race ./...` and `node --test test/ui-regression.test.cjs` without contacting providers.

## Rate Limiting & Best Practices

[boardhttp](pkg/boardhttp/client.go) identifies Cask Watch and shares pacing across clients for each hostname. Inventory requests wait for the prior response to close. Request starts are separated by the longer of the configured interval and a published crawl delay. The request budget includes retries and excludes the single robots.txt check.

| Source | Minimum interval | Per-process maximum |
| --- | --- | --- |
| Wake | 1 second | 5,000 requests |
| Virginia | 1 second | 1,000 requests |
| Durham, NC warehouse and new hosts | 2 seconds | 64 requests |
| New Hanover and High Point imports | Offline | 0 board requests |

The client checks crawler rules before fetching inventory. Missing rules (HTTP 404 or 410) use local limits. Denied paths, unreadable rules and redirects stop lookups. HTTP 401 and 403 require access review. HTTP 429 or a Retry-After header stops requests for the run and records the later of six hours or the server's deadline. A fresh run checks the saved restrictions before scanning. The [rollout guide](docs/nc-boards.md#rollout-and-access-restrictions) covers recovery.

## Deployment Pipeline

### Inventory refresh

1. NC runs start every six hours. [Virginia](.github/workflows/refresh-virginia.yml) has its own daily workflow, queue and `virginia-checks` artifact, so neither region waits for the other. Manual and scheduled NC runs share one queue on `main`. The workflow restores the latest `inventory-checks` artifact from this workflow on the same repository’s main branch, including prior failed attempts. If access state exists without NC stock, the workflow bootstraps stock from the last successful numbered snapshot. Empty access state is initialized only on the first run or a verified migration from the legacy combined tracker. Invalid or unexpectedly missing state stops collection.
2. The NC scraper reads the detailed [warehouse table](https://abc2.nc.gov/StoresBoards/Stocks). The preparation script combines previously stocked codes, the bundled `nc-products.json`, the last successful `nc-catalog.json` and the new report, in that order. Later sources override metadata by five-digit NC code. An absent listing or zero warehouse cases cannot establish that a store sold out.
3. A failed, malformed or unusually short report (under 80% of the bundled code count) produces a warning. The tracker continues with known products. A damaged saved catalog stops the run to avoid silently losing coverage. [The NC workflow](scripts/refresh-nc.sh) uses the merged catalog. Durham runs separately so a denial there can preserve its original dated counts while Wake continues. A failed Wake scan prevents publication. A manual Durham-only run uses the validated published Wake and Virginia files, skips the warehouse call and requires a successful Durham scan.
4. The NC workflow carries the [newest Virginia report](scripts/latest-virginia.sh) byte for byte. The Virginia workflow uploads `virginia-report` only after a complete, nonempty [check](docs/inventory-access.md#virginia). NC requires a nonempty, dated Virginia array. [Cache handling](scripts/inventory-cache.sh) preserves access restrictions, the last completed Wake file and its catalog. A Durham-only run preserves that Wake cache. Durham has its own snapshot and [rolling observations](docs/nc-boards.md#durham-history). The manual `cached_only` option builds from completed NC work without changing the cache or contacting providers.
5. Only a successful refresh publishes the numbered artifact with `inventory-va.json`, `inventory-nc.json` and `nc-catalog.json`, plus `inventory-durham.json` and `durham-watch.json` when enabled. The numbered NC report remains Wake-only for existing native clients. The deployment cannot use the cache artifact.

### Frontend deployment

With the [private stock publisher](cloudflare/DEPLOYMENT.md#private-stock-publisher) enabled, a separate job validates a successful pair and publishes it through an authenticated Worker. With `CASK_WATCH_R2_WEB=true`, R2 serves the Wake and Virginia reports. Pages embeds the board watchlists and combines their counts with Wake after validating the NC report. Native clients can request `inventory-durham.json` and `inventory-newhanover.json` separately. Both use the numbered NC refresh artifact. The Wake and Virginia reports remain unchanged.

Published reports use one [compact format](scripts/compact-stock.cjs) on Pages, in R2 and in Stash. The tracker’s own files, which the refresh workflows pass between runs, keep one full row per count.

```json
{
  "state": "NC",
  "stores": [{ "id": "…", "county": "Wake", "board": "…", "address": "…", "url": "…", "mixedUse": true, "at": [35.87, -78.57], "checked": "…" }],
  "products": [{ "id": "20611", "name": "…", "price": 2999, "month": "2026-12", "listing": "Listed", "checked": "…",
    "stock": [[0, 12, 14, 1798084700, "2026-12-01"]] }]
}
```

Each `stock` entry is a store’s position in `stores`, then the quantity, previous quantity, time unchanged since (Unix seconds) and the board’s record date. Trailing unknown values are left off and earlier ones are `null`. Empty fields are omitted. A product without its own `checked` time uses the store’s, which is how Virginia is checked. Durham and New Hanover add a `watch` array. New Hanover keeps `observedAt` for every search and includes `quantity` and `locations` only for positive matches. An unmatched search leaves availability unknown.

R2 stores a version of each report under a publication number, the sum of the latest successful NC and Virginia run numbers. It rises when either region updates and stays the same on a retry. The publisher verifies lossless gzip compression when it reduces the payload. Original JSON hashes identify a complete pair regardless of storage encoding. A new client can read a single version without downloading or replaying earlier reports.

1. Publishes after a successful NC or Virginia refresh on `main`, a frontend change on `main`, or a manual run on `main`.
2. Serializes deployments and reads the current frontend and latest successful `main` inventory after entering the queue. The newest Virginia report replaces the copy in that NC snapshot. The triggering region must be at least as recent as its refresh. Missing or invalid files stop publication.
3. Injects the Google Maps API key into `index.html`
4. Publishes the static assets to [Cloudflare Pages](cloudflare/DEPLOYMENT.md). The [embedding script](scripts/embed-watch.cjs) checks product IDs, counts and timestamps before including the Durham snapshot. Pages includes the Wake and Virginia files only when the R2 web routes are disabled. The full catalog and rolling history stay in Actions.

**Key Files**:
- `.github/workflows/inventory-refresh.yml`: Inventory refresh workflow
- `.github/workflows/refresh-virginia.yml`: Daily Virginia refresh workflow
- `.github/workflows/publish-stock.yml`: Regional reports and separate Durham and New Hanover coverage using GitHub OIDC
- `scripts/prepare-inventory.sh` restores the cache and builds the catalog. Run `bash test/prepare-inventory.sh` with jq to test it offline.
- `.github/workflows/deploy-cloudflare.yml`: Frontend deploy workflow
- `scripts/stage-inventory.sh --check-refresh` validates the assembled pair and optional Durham files before upload. Without arguments it checks the published snapshot number and both regional files before staging them. Run `bash test/stage-inventory.sh` and `bash test/refresh-nc.sh` with jq and Node.js to test these paths offline.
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
