#!/bin/bash
# Prefer completed NC work, even if a later Virginia step failed.
set -euo pipefail
shopt -s nullglob

snapshots=(snapshots/inventory-*)
if [[ ${#snapshots[@]} -gt 1 ||
      ( ${#snapshots[@]} -eq 1 && ! ${snapshots[0]} =~ ^snapshots/inventory-[0-9]+$ ) ]]; then
  echo "::error::Expected at most one previous inventory snapshot."
  exit 1
fi
# Later catalog sources override older metadata for the same product code.
layers=(nc-products.json)
previous=${snapshots[0]:-}
if [[ -e refresh-cache/inventory-nc.json || -e refresh-cache/nc-catalog.json ]]; then
  previous=refresh-cache
  if [[ ! -s refresh-cache/nc-catalog.json ]]; then
    echo "::error::Missing catalog for the NC refresh cache."
    exit 1
  fi
fi
if [[ -n "$previous" ]]; then
  if ! jq -se 'length == 1 and (.[0] | type == "array" and all(.[];
    .["bt.state"] == "NC" and (.["bt.productId"] | test("^[0-9]{5}$")) and
    (.["bt.quantity"] | type == "number" and . > 0 and . == floor)
  ))' "$previous/inventory-nc.json" >/dev/null; then
    echo "::error::Missing or invalid NC stock in $previous."
    exit 1
  fi
  echo "Using cache from $previous"
  cp "$previous/inventory-nc.json" inventory-nc.json
  # Carry forward any stocked codes outside the catalogs. Older snapshots
  # include only inventory, so always give catalog metadata precedence.
  jq '[.[] | select(.["bt.state"] == "NC") |
    {nc_code: .["bt.productId"], brand_name: .["bt.productName"], listing_type: .["bt.listingType"]}]
    | unique_by(.nc_code)' inventory-nc.json > nc-stocked.json
  layers=(nc-stocked.json nc-products.json)
fi

valid_catalog() {
  jq -se 'length == 1 and (.[0] | type == "array" and length > 0 and
    length == (unique_by(.nc_code) | length) and all(.[];
      (.nc_code | test("^[0-9]{5}$")) and
      (.brand_name | test("\\S")) and
      (.listing_type | test("^(Listed|Limited|Allocation|Barrel|Christmas)$"))
    ))' "$1" > /dev/null
}

valid_catalog nc-products.json || { echo "::error::Invalid bundled NC catalog."; exit 1; }
if [[ -n "$previous" && -f "$previous/nc-catalog.json" ]]; then
  # A previous merge includes at least the bundled catalog. A partial but
  # well-formed file must not silently replace it and discard tracked codes.
  if ! valid_catalog "$previous/nc-catalog.json" ||
     ! jq -e --slurpfile seed nc-products.json 'length >= ($seed[0] | length)' "$previous/nc-catalog.json" >/dev/null; then
    echo "::error::Invalid or incomplete previous NC catalog."
    exit 1
  fi
  layers+=("$previous/nc-catalog.json")
fi

if [[ ${CACHE_ONLY:-false} == true ]]; then
  # Republish the exact completed scan. Never bootstrap a recovery from an
  # older successful pair or change its catalog during a frontend release.
  [[ $previous == refresh-cache ]] || { echo "::error::Missing completed NC cache."; exit 1; }
  cp refresh-cache/nc-catalog.json nc-catalog.json
  exit 0
fi

# Compare report size to the fixed seed, never to the growing union.
known=$(jq -s 'add | unique_by(.nc_code) | length' "${layers[@]}")
if [[ -f nc-report.json ]] && valid_catalog nc-report.json &&
   jq -e --slurpfile seed nc-products.json 'length >= ($seed[0] | length) * 0.8' nc-report.json >/dev/null; then
  layers+=(nc-report.json)
else
  echo "::warning::NC warehouse report unavailable or incomplete. Reusing known NC codes."
fi
jq -cs 'map(INDEX(.nc_code)) | add | [.[]] | sort_by(.nc_code)' "${layers[@]}" > nc-catalog.json
valid_catalog nc-catalog.json || { echo "::error::Invalid merged NC catalog."; exit 1; }

count=$(jq length nc-catalog.json)
echo "Checking $count NC products ($((count - known)) new codes)."
