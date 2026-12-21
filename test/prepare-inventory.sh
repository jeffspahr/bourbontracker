#!/bin/bash
# Exercise the same working directory layout as an inventory refresh runner.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT

prepare() {
  bash "$root/scripts/prepare-inventory.sh"
}

start_run() {
  mkdir "$tmp/$1"
  cd "$tmp/$1"
  cat > nc-products.json <<'JSON'
[
  {"nc_code":"00001","brand_name":"Off report","listing_type":"Listed"},
  {"nc_code":"00002","brand_name":"Changed","listing_type":"Listed"}
]
JSON
}

start_run legacy
mkdir -p snapshots/inventory-42
echo '[]' > snapshots/inventory-42/inventory-va.json
cat > snapshots/inventory-42/inventory-nc.json <<'JSON'
[
  {"bt.state":"NC","bt.county":"Wake","bt.productId":"00001","bt.productName":"Off report","bt.listingType":"Listed","bt.quantity":4},
  {"bt.state":"NC","bt.county":"Wake","bt.productId":"00003","bt.productName":"Only in cache","bt.listingType":"Limited","bt.quantity":2}
]
JSON
prepare
cmp inventory-nc.json snapshots/inventory-42/inventory-nc.json
cmp inventory-nc.json.previous inventory-nc.json
cmp inventory-va.json.previous snapshots/inventory-42/inventory-va.json
[[ ! -e inventory-nc.json.empty ]]
# A first scrape failure cannot mark the next successful expansion as already seen.
[[ ! -e nc-catalog.json && ! -e nc-catalog.json.previous ]]
jq -e 'map(.nc_code) == ["00001","00002","00003"]' nc-active.json >/dev/null

start_run unchanged
cp -R ../legacy/snapshots .
cp nc-products.json nc-report.json
prepare
[[ ! -e nc-catalog.json ]] || { echo 'A report without new codes consumed the initial baseline'; exit 1; }

start_run expansion
cp -R ../unchanged/snapshots .
cat > nc-report.json <<'JSON'
[
  {"nc_code":"00004","brand_name":"New","listing_type":"Barrel","total_available":0},
  {"nc_code":"00002","brand_name":"Updated","listing_type":"Allocation"}
]
JSON
prepare
[[ ! -e nc-catalog.json.previous ]]
cmp nc-catalog.json nc-active.json
jq -e 'map(.nc_code) == ["00001","00002","00003","00004"] and .[1].listing_type == "Allocation" and .[1].brand_name == "Updated"' nc-active.json >/dev/null

start_run later
mkdir -p snapshots/inventory-43
cp ../legacy/snapshots/inventory-42/inventory-*.json ../expansion/nc-catalog.json snapshots/inventory-43/
echo '{"00002":"2026-12-21T06:00:00Z"}' > snapshots/inventory-43/inventory-nc.json.empty
prepare
cmp inventory-nc.json.empty snapshots/inventory-43/inventory-nc.json.empty
cmp nc-catalog.json.previous ../expansion/nc-catalog.json
cmp nc-active.json ../expansion/nc-catalog.json
cmp nc-active.json nc-catalog.json

start_run updated
cp -R ../later/snapshots .
cat > nc-report.json <<'JSON'
[
  {"nc_code":"00001","brand_name":"Live","listing_type":"Christmas"},
  {"nc_code":"00005","brand_name":"Later addition","listing_type":"Barrel"}
]
JSON
prepare
jq -e 'map(.nc_code) == ["00001","00002","00003","00004","00005"] and .[0].listing_type == "Christmas" and .[1].listing_type == "Allocation"' nc-active.json >/dev/null

start_run cold
mkdir -p snapshots/inventory-44
cp ../later/inventory-nc.json.empty snapshots/inventory-44/
cp ../expansion/nc-report.json .
prepare
[[ ! -e inventory-nc.json.empty ]]
[[ ! -e inventory-nc.json.previous && ! -e inventory-va.json.previous ]]
jq -e 'map(.nc_code) == ["00001","00002","00004"]' nc-catalog.json >/dev/null

start_run truncated
cp -R ../later/snapshots .
jq '.[0:1]' ../expansion/nc-report.json > nc-report.json
prepare
cmp nc-catalog.json ../expansion/nc-catalog.json

start_run duplicate
jq '.[0] = .[1]' ../expansion/nc-report.json > nc-report.json
prepare
[[ ! -e nc-catalog.json ]]
jq -e 'map(.nc_code) == ["00001","00002"]' nc-active.json >/dev/null

start_run ambiguous
mkdir -p snapshots/inventory-41 snapshots/inventory-42
if prepare >log 2>&1; then
  echo 'Accepted ambiguous snapshots'
  exit 1
fi

start_run corrupt
cp -R ../later/snapshots .
for invalid in 'null' '[]' '[{}]' '[{"nc_code":"00001"},{"nc_code":"00001"}]' \
    '[{"nc_code":"00001","brand_name":"Partial","listing_type":"Listed"}]'; do
  echo "$invalid" > snapshots/inventory-43/nc-catalog.json
  if prepare >log 2>&1; then
    echo "Accepted damaged previous catalog $invalid"
    exit 1
  fi
done
