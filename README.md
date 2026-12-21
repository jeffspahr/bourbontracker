# Cask Watch

<p align="center">
  <img src="logo.svg" alt="Cask Watch Logo" width="400"/>
</p>

[![CI](https://github.com/jeffspahr/bourbontracker/actions/workflows/main.yml/badge.svg)](https://github.com/jeffspahr/bourbontracker/actions/workflows/main.yml)
[![Release](https://img.shields.io/github/v/release/jeffspahr/bourbontracker)](https://github.com/jeffspahr/bourbontracker/releases)
[![Docker](https://img.shields.io/badge/docker-ghcr.io-blue)](https://github.com/jeffspahr/bourbontracker/pkgs/container/bourbontracker)
[![Go Version](https://img.shields.io/github/go-mod/go-version/jeffspahr/bourbontracker)](https://github.com/jeffspahr/bourbontracker/blob/main/go.mod)
[![License](https://img.shields.io/github/license/jeffspahr/bourbontracker)](https://github.com/jeffspahr/bourbontracker/blob/main/LICENSE)

Track rare bourbon and spirits availability across multiple states' ABC stores with real-time inventory monitoring, smart caching, and interactive map visualization.

> **v2.0.0** - Now tracking **48,850+ items** across Virginia ABC and North Carolina with intelligent caching and listing type filters!

## Features

- 🗺️ **Interactive Google Maps visualization** - See spirits inventory on a color-coded map with geocoded locations
- 🌎 **Multi-state support** - Virginia ABC and North Carolina Wake County
- 🧠 **Smart caching** - Reuses recent Wake County inventory between scans
- 🏷️ **Listing type filters** - Filter NC products by Limited, Allocation, Listed, Barrel, Christmas
- 📊 **Comprehensive tracking** - 48,850+ items including rare allocations (Pappy, Blanton's, Buffalo Trace, etc.)
- ⚡ **Optimized performance** - Conservative rate limiting prevents 429 errors
- 🔒 **Secure** - API keys stored in gitignored config files
- 🐳 **Containerized** - Docker image with multi-arch support (amd64/arm64)
- 🔧 **Modular architecture** - Easy to add new states/counties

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

# Custom output files
./tracker -va -wake -output-va my-va.json -output-nc my-nc.json

# Custom product list (for VA ABC)
./tracker -products my-products.json

# Custom store list (for VA ABC)
./tracker -stores my-stores
```

## Supported Regions

### Virginia ABC (`-va`)
- **Stores**: 380 in the bundled Virginia store list
- **Method**: REST API at `abc.virginia.gov`
- **Product IDs**: Numeric codes (e.g., `018006` for Buffalo Trace)
- **Products Tracked**: ~48 curated rare/allocated spirits
- **Coordinates**: Yes (latitude/longitude for each store)

### Wake County NC (`-wake`)
- **Stores**: 27 known Wake County locations
- **Method**: HTML parsing via web scraping at `wakeabc.com`
- **Product Search**: NC Codes from state warehouse (e.g., `18366` for Buffalo Trace)
- **Products Tracked**: All 3,167 products from NC ABC warehouse catalog
- **Listing Types**: Limited, Allocation, Listed, Barrel, Christmas
- **Coordinates**: Yes (geocoded latitude/longitude for known addresses)
- **Smart Caching**:
  - "Listed" products: Update every 24 hours
  - Limited/Allocation/Barrel/Christmas: Update hourly
  - Failed or incomplete checks stop the refresh before publishing new stock.

### Performance Stats
- **Total Items**: 48,850+ tracked across both states
- **Fresh Deployment**: ~36 minutes (full scan of all products)
- **Scheduled Runs**: ~3-5 minutes (with smart caching)
- **Rate Limiting**: Conservative (3 concurrent, 1 second delay) to prevent 429 errors

See [ARCHITECTURE.md](ARCHITECTURE.md) for details on adding new states/counties.

## Run using Docker
```bash
# Pull the latest version
docker pull ghcr.io/jeffspahr/bourbontracker:latest

# Mount only the output directory so the image keeps its tracker and catalogs.
docker run --rm -v "$PWD:/data" ghcr.io/jeffspahr/bourbontracker:latest \
  /root/tracker -va -wake -output-va /data/inventory-va.json -output-nc /data/inventory-nc.json
```

## Alert preferences and testing

Copy `subscriptions.example.json` to `subscriptions.json` for local use. Use `mailgun.enabled: false` to disable delivery. Older configs using `smtp` are read for sender settings. When both blocks are present, `mailgun` takes precedence. Configurations without an enabled flag retain the original delivery default.

For each enabled subscriber, set `alert_on.new_product_at_store` and `alert_on.quantity_increase` independently. Omitting `alert_on` enables new arrivals only. A county-only filter limits alerts to the selected counties. To include Virginia as well, explicitly include both VA and NC in `states`. A missing or invalid snapshot skips comparisons for that region.

```bash
./scripts/validate-subscriptions.sh subscriptions.example.json
go run ./cmd/alerter -dry-run -subscriptions test/subscriptions.test.json \
  -previous-nc test/old-inventory-nc.json -current-nc test/new-inventory-nc.json
```

The dry run previews two matching subscriptions without contacting Mailgun.

## Offline regression tests

```bash
go test -race ./...
node --test test/ui-regression.test.cjs
python3 test/geocoding_test.py
```

# Architecture in Kubernetes
 <img src="bourbontracker.png">
