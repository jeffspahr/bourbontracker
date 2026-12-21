#!/bin/bash
# Run in a fresh checkout after downloading the last successful main artifact.
set -euo pipefail
shopt -s nullglob

snapshots=(snapshots/inventory-*)
if [[ ${#snapshots[@]} -gt 1 ||
      ( ${#snapshots[@]} -eq 1 && ! ${snapshots[0]} =~ ^snapshots/inventory-[0-9]+$ ) ]]; then
  echo "::error::Expected at most one previous inventory snapshot."
  exit 1
fi
if (( ${#snapshots[@]} )); then
  previous=${snapshots[0]}
  echo "Using cache from $previous"
  for file in inventory-va.json inventory-nc.json nc-catalog.json; do
    if [[ -f "$previous/$file" ]]; then
      cp "$previous/$file" "$file.previous"
    fi
  done
  if [[ -f "$previous/inventory-nc.json" && -f "$previous/inventory-nc.json.empty" ]]; then
    cp "$previous/inventory-nc.json.empty" inventory-nc.json.empty
  fi
fi

# Newer catalog metadata takes priority. A missing warehouse listing says
# nothing about bottles still on a Wake store shelf.
layers=(nc-products.json)
if [[ -f inventory-nc.json.previous ]]; then
  cp inventory-nc.json.previous inventory-nc.json
  # Carry forward any stocked codes outside the catalogs. Older snapshots
  # include only inventory, so always give catalog metadata precedence.
  jq '[.[] | select(.["bt.state"] == "NC" and .["bt.county"] == "Wake") |
    {nc_code: .["bt.productId"], brand_name: .["bt.productName"], listing_type: .["bt.listingType"]}]
    | unique_by(.nc_code)' inventory-nc.json.previous > nc-stocked.json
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
if [[ -f nc-catalog.json.previous ]]; then
  # A previous merge includes at least the bundled catalog. A partial but
  # well-formed file must not silently replace it and discard tracked codes.
  if ! valid_catalog nc-catalog.json.previous ||
     ! jq -e --slurpfile seed nc-products.json 'length >= ($seed[0] | length)' nc-catalog.json.previous >/dev/null; then
    echo "::error::Invalid or incomplete previous NC catalog."
    exit 1
  fi
  layers+=(nc-catalog.json.previous)
fi

# Compare report size to the fixed seed, never to the growing union.
known=$(jq -s 'add | unique_by(.nc_code) | length' "${layers[@]}")
if [[ -f nc-report.json ]] && valid_catalog nc-report.json &&
   jq -e --slurpfile seed nc-products.json 'length >= ($seed[0] | length) * 0.8' nc-report.json >/dev/null; then
  layers+=(nc-report.json)
else
  echo "::warning::NC warehouse report unavailable or incomplete. Reusing known NC codes."
fi
jq -cs 'map(INDEX(.nc_code)) | add | [.[]] | sort_by(.nc_code)' "${layers[@]}" > nc-active.json
valid_catalog nc-active.json || { echo "::error::Invalid merged NC catalog."; exit 1; }

# A valid report can change metadata without expanding coverage. Keep the
# first-scan alert guard until a report actually adds a previously unseen code.
count=$(jq length nc-active.json)
if [[ -f nc-catalog.json.previous || $count -gt $known ]]; then
  cp nc-active.json nc-catalog.json
fi
echo "Checking $count NC products ($((count - known)) new codes)."
