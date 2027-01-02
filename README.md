# Cask Watch

<p align="center">
  <img src="logo.svg" alt="Cask Watch Logo" width="400"/>
</p>

[![CI](https://github.com/jeffspahr/bourbontracker/actions/workflows/main.yml/badge.svg)](https://github.com/jeffspahr/bourbontracker/actions/workflows/main.yml)
[![Release](https://img.shields.io/github/v/release/jeffspahr/bourbontracker)](https://github.com/jeffspahr/bourbontracker/releases)
[![Docker](https://img.shields.io/badge/docker-ghcr.io-blue)](https://github.com/jeffspahr/bourbontracker/pkgs/container/bourbontracker)
[![Go Version](https://img.shields.io/github/go-mod/go-version/jeffspahr/bourbontracker)](https://github.com/jeffspahr/bourbontracker/blob/main/go.mod)
[![License](https://img.shields.io/github/license/jeffspahr/bourbontracker)](https://github.com/jeffspahr/bourbontracker/blob/main/LICENSE)

Track rare bourbon and spirits across Virginia ABC and [selected North Carolina ABC boards](docs/nc-boards.md). [Cask Watch](https://caskwatch.com) uses Cloudflare Access for sign-in. The [hosted site](cloudflare/DEPLOYMENT.md) publishes both regions after successful inventory refreshes.

## Features

- 🗺️ **Interactive Google Maps visualization** - See spirits inventory on a color-coded map with geocoded locations
- 🌎 **Multi-state support** - Virginia ABC and North Carolina, with local ABC board filters
- 🧠 **Smart caching** - Reuses recent NC stock and confirmed empty results by board and product
- 🏷️ **Listing type filters** - Filter NC products by Limited, Allocation, Listed, Barrel, Christmas
- 📊 **Product coverage** - A curated Virginia list and an automatically updated NC catalog
- ⚡ **Rate limiting** - Spaced requests reduce throttling during inventory scans
- 🔒 **Maps configuration** - Local keys stay in ignored `config.js`. The hosted map uses a browser key that must be restricted to the intended sites and API.
- 🐳 **Containerized** - Docker image with multi-arch support (amd64/arm64)
- 🔧 **Modular architecture** - Easy to add new states/counties

## Bottle prices

The product picker shows a price when all matching stores report the same amount. Store details show each bottle's price next to its product code. Missing prices never hide inventory. Prices are in USD per bottle and may differ at checkout.

- **Wake County** uses the price from the exact PLU in [Wake ABC inventory results](https://wakeabc.com/search-our-inventory/). Prices refresh with inventory, including the existing cache period for listed products.
- **Virginia** shows dated list prices from [Virginia ABC product pages](https://www.abc.virginia.gov/products/limited-availability). The store inventory API returns stock only. The [price table](pkg/va/abc/prices.go) is maintained manually. Verify the exact six-digit code and bottle size on the linked page before updating cents and the observation month. Each entry expires after three calendar months including the observation month. Omit unverified codes, even for another size of the same product.

Inventory JSON uses optional integer `bt.priceCents` and, for dated list prices, `bt.priceMonth` in `YYYY-MM` format. Older snapshots remain usable.

### Rare bottles in North Carolina

Choose **North Carolina → NC filter → Rare bottles** to combine Allocation and Limited with curated specialty whiskeys sold under other classifications. The picker and store details show the original listing type. The regular Listed filter still includes these products.

The curated list uses exact NC product codes in `rareNCCodes` in `index.html`. Add new vintages and sizes explicitly after checking the NC catalog name. The list includes regional editions, unusual finishes and select age statements. It does not measure scarcity or confirm shelf availability.

### More NC filters

- **Barrel Picks** uses the NC Barrel category, including private selections outside whiskey.
- **Hidden Gems** shows curated Listed bottles such as Heaven Hill Double Mash. It includes the Listed picks from Rare bottles.
- **Best Value** compares each store’s reported price with an editorial ceiling for that exact product code. Store details explain the pick. These limits reflect our assessment of age, proof, style and reviews. They are not live review scores. Unpriced bottles remain available through other filters.

### North Carolina boards

Choose **North Carolina** to see the **ABC board** filter when multiple boards are covered. The same NC product code spans boards. The map and store list keep each location separate. Mixed beverage pickup stores also serve bars and restaurants, so some bottles may be reserved for those orders. These counts and older imported records appear under **To verify**. See [coverage, sources and rollout](docs/nc-boards.md).

### Shelf checks

In a Wake map popup or expanded store, choose **Check shelf** and record **On shelf** or **Not seen**. The row shows your latest dated observation for that store and product. Open the same control and expand **My Wake checks** to review or remove entries and see how often you found a bottle at each confidence level.

The latest 200 checks stay in this browser’s local storage. Clearing site data removes them. Checks record the confidence at observation time and never change ABC inventory or the estimated confidence. A past sighting does not guarantee stock today.

### Wake shelf confidence

Expand a store in the list or open a map marker to see the reason beside each Wake product. The [Wake ABC feed](https://wakeabc.com/search-our-inventory/) can include pending orders and deliveries. No rating confirms a bottle is available or reserved.

- **Moderate** means the reported count increased since the previous check.
- **Low** means the check is overdue (36 hours for Listed, 12 hours otherwise), or a small count fell or stayed unchanged for at least 36 hours. A small count means up to five bottles for Allocation and two for other listings.
- **Unknown** covers first observations, insufficient history and other ambiguous changes.

The tracker compares each product code and store address with the previous successful snapshot. Cached rows keep their original timestamps. A missing row, listing change or gap over 24 hours (48 for Listed) resets the comparison. These are conservative heuristics. The app never hides stock based on confidence.

## Visualization Options

### Option 1: Google Maps (Simple, Recommended)

Interactive map showing spirits locations and quantities. Perfect for local use or simple deployments.

**Quick Start:**
```bash
# Optional for the map. The store list works without a key.
# Copy config.example.js to config.js and set your Google Maps API key.

# Build the tracker
go build -o tracker ./cmd/tracker

# Generate inventory-va.json and inventory-nc.json
./tracker -va -wake

# Start local web server
python3 -m http.server 8000 --bind 127.0.0.1

# Open http://localhost:8000 in your browser
```

See [MAP_USAGE.md](MAP_USAGE.md) for detailed setup instructions.

**Screenshots:**

<p align="center">
  <img src="screenshots/map-overview.png" alt="Map Overview" width="800"/>
  <br/>
  <em>Interactive Google Maps view showing spirits inventory across Virginia ABC stores</em>
</p>

<p align="center">
  <img src="screenshots/product-filter.png" alt="Product Filter" width="800"/>
  <br/>
  <em>Product filter dropdown with multi-select capability</em>
</p>

<p align="center">
  <img src="screenshots/store-detail.png" alt="Store Detail" width="600"/>
  <br/>
  <em>Store marker showing product details and quantities</em>
</p>

### Option 2: Elasticsearch + Kibana (Advanced)

Full ELK stack deployment for historical data, time-series analysis, and alerting. Ideal for production Kubernetes environments.

The app outputs inventory data in JSON format which is picked up by Filebeat and shipped to an Elasticsearch cluster. End-to-end Kubernetes manifests are included in the `k8s/` directory.

See Architecture section below for details.

---

Inspired by https://github.com/misfitlabs/pappytracker

## Update Virginia products

Edit [products.py](products.py) and keep each six-digit product code in quotes so leading zeros survive. From the repository root, regenerate the catalog and commit both files together. The generator rejects duplicate codes. CI checks that its output matches `products.json`.

Virginia ABC posts a [price list with codes](https://www.abc.virginia.gov/products/products-faqs/product-downloads) every quarter. Use the Excel file, since the Q4 2026 PDF ends before the bourbon section. Every code goes into the same request to each store, so a longer list adds no requests. Before adding many more, test the full list against one store with `-stores`.

```bash
python3 -B dict2json.py > products.json.tmp && mv products.json.tmp products.json
```

# Generate List of Stores
```go run ./cmd/generate-store-list```

# Run the Tracker

## Command Line Options
```bash
# Virginia ABC only (default)
./tracker

# Virginia ABC + Wake County NC
./tracker -va -wake

# Wake County NC only
./tracker -va=false -wake

# Wake plus a small Durham watchlist
./tracker -va=false -nc-boards wake,durham -nc-watch 18366,27127

# Custom output files
./tracker -va -wake -output-va my-va.json -output-nc my-nc.json

# Custom product list (for VA ABC)
./tracker -products my-products.json

# Custom store list (for VA ABC)
./tracker -stores my-stores
```

## Supported Regions

### Virginia ABC (`-va`)
- The hosted refresh checks Virginia [once a day](docs/inventory-access.md#virginia). If a check fails, the site keeps the last published report with its original dates. Confirm availability with the store.
- **Stores**: 380 in the bundled Virginia store list
- **Method**: REST API at `abc.virginia.gov`
- **Product IDs**: Numeric codes (e.g., `018006` for Buffalo Trace)
- The bundled list contains 642 codes: rare bottles plus the bourbons, ryes and other American whiskeys that Virginia regularly stocks. [Virginia ABC hides limited-release inventory](https://www.abc.virginia.gov/products/limited-availability/limited-availability-faqs). A missing report cannot establish a sellout.
- **Coordinates**: Yes (latitude/longitude for each store)

### Wake County NC (`-wake`)
- **Stores**: 28 known address keys, including historical locations
- **Method**: HTML parsing via web scraping at `wakeabc.com`
- **Product Search**: NC Codes from state warehouse (e.g., `18366` for Buffalo Trace)
- **Products tracked** — Local runs start with 3,167 bundled codes. The scheduled workflow adds NC warehouse codes and retains known products still on store shelves. To use the expanded catalog locally, download `nc-catalog.json` from the latest successful refresh artifact and run `./tracker -va=false -wake -nc-products nc-catalog.json`.
- **Listing Types**: Limited, Allocation, Listed, Barrel, Christmas
- **Coordinates**: Yes (geocoded latitude/longitude for known addresses)
- **Smart Caching**:
  - Stock and confirmed empty responses are reusable for 24 hours for Listed products and one hour for other categories. New codes and listing changes trigger a lookup at the next scan.
  - A failed warehouse report leaves known products eligible for scanning. Failed store checks stop the refresh before publication.

### Additional NC boards

- **Durham** supports an opt-in watchlist of up to 24 five-digit NC product codes and ten store locations. The default list covers 15 products.
- **High Point** uses the same 15 default codes. The [website watchlist and CSV history](docs/nc-boards.md#high-point-stock-reports) use manual readings of seven store counts. Scheduled releases preserve the original check times.
- **[New Hanover](https://caskwatch.com/?board=newhanover)** compares the same 15 bottles. [Download the history](https://caskwatch.com/new-hanover-history.csv) for all recorded sizes, including supplemental checks. Each release imports [dated ABCGo observations](docs/nc-boards.md#new-hanover-imports) without querying the board. The search does not show store count times.
- [Other board searches and shipment references](docs/nc-boards.md) stay separate from reported retail inventory.

### Scheduled coverage

Scheduled checks cover NC every six hours and Virginia once a day. Virginia keeps its own observation time when a new NC report is published. In **All Regions**, the latest check can be newer than the Virginia report. Virginia counts at least 12 hours old or without a valid check time appear under **To verify** and stay out of the retail total.

[Refresh Inventory](.github/workflows/inventory-refresh.yml) is scheduled every six hours at 00:17, 06:17, 12:17 and 18:17 UTC for NC. [Refresh Virginia](.github/workflows/refresh-virginia.yml) runs separately at 11:47 UTC. Both support manual runs on `main`, and each publishes its region without waiting for the other. The website embeds Durham stock and coverage. The [stock publisher](cloudflare/DEPLOYMENT.md#private-stock-publisher) delivers them separately so existing clients can keep reading the original pair. With `NC_BOARDS=wake,durham`, the [15-code Durham watchlist](cmd/tracker/durham-watch.txt) runs alongside Wake. The coverage panel shows each product’s last check. The [history file](docs/nc-boards.md#durham-history) retains each new observation across runs. Live inventory requests run one at a time per host and honor crawler rules, denials and server retry delays. Keep `inventory-checks.state` beside the inventory files between runs. [Access notes](docs/inventory-access.md) explain what a refusal means, how to interpret release listings and which existing public records could help.

See [ARCHITECTURE.md](ARCHITECTURE.md) for details on adding new states/counties.

## Run using Docker
```bash
# Pull the latest version
docker pull ghcr.io/jeffspahr/bourbontracker:latest

# Mount only the output directory so the image keeps its tracker and catalogs.
docker run --rm -v "$PWD:/data" ghcr.io/jeffspahr/bourbontracker:latest \
  /root/tracker -va -wake -output-va /data/inventory-va.json -output-nc /data/inventory-nc.json
```

## Offline regression tests

```bash
go test -race ./...
node --test test/ui-regression.test.cjs
python3 test/geocoding_test.py
python3 -B dict2json.py | diff -u products.json -
bash test/prepare-inventory.sh
bash test/stage-inventory.sh
bash test/refresh-nc.sh
node --test test/publish-stock.test.cjs
```

# Architecture in Kubernetes
 <img src="bourbontracker.png">
