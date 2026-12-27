#!/bin/bash
# A Durham interruption must never trigger another board scan or remove Wake.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
case "${NC_BOARDS:-wake}" in
  wake) [[ ${DURHAM_ONLY:-false} != true && -z ${NC_WATCH:-} ]] || {
    echo "::error::Enable wake,durham for a Durham watchlist."
    exit 1
  } ;;
  wake,durham) watch=${NC_WATCH:-$(cat "$root/cmd/tracker/durham-watch.txt")} ;;
  *) echo "::error::Production NC_BOARDS must be wake or wake,durham."; exit 1 ;;
esac

# The workflow stages the last successful main pair. Preserve the exact VA
# bytes, including the observation dates, while its inventory path is disallowed.
dated_report() {
  jq -e 'length > 0 and all(.[];
    .["@timestamp"] | type == "string" and
    (sub("\\.[0-9]{1,9}Z$"; "Z") | (try (fromdateiso8601 | todateiso8601) catch null) == .)
  )' "$1" >/dev/null || { echo "::error::Missing or undated inventory in $1"; exit 1; }
}
dated_report deploy/inventory-va.json
cp deploy/inventory-va.json .
echo "::warning::Virginia collection paused. Keeping the last published observations with their original dates."

# Publish only the latest evidence for each active code. Earlier observations,
# including products removed from the watch, stay in the history file.
watch_from_history() {
  jq -enc --arg codes "$1" --slurpfile stock inventory-durham.json '
    (reduce inputs as $item ({}; .[$item.productId] = $item)) as $history |
    ($codes | split(",") | map(gsub("^\\s+|\\s+$"; "")) | unique | map($history[.])) |
    if any(.[]; . == null) then error("missing Durham observation") else . end |
    # Zero counts belong in history only. Compare every positive store, even
    # when a partially missing product would still appear to be in stock.
    ([.[] | .productId as $code | .stores[]? | select(.quantity > 0) |
      [$code, .id, .quantity, (.mixedUse // false)]] | sort) as $expected |
    ($stock[0] | map([.["bt.productId"], .["bt.storeId"], .["bt.quantity"], (.["bt.mixedUse"] // false)]) | sort) as $actual |
    if $expected != $actual then error("Durham history and store counts disagree")
    else map({productId, productName, observedAt, status}) end
  ' refresh-cache/durham-history.jsonl
}

restore_durham() {
  cp refresh-cache/inventory-durham.json .
  watch_from_history "$1" > durham-watch.json
  cmp refresh-cache/durham-watch.json durham-watch.json
}

if [[ ${CACHED_ONLY:-false} == true ]]; then
  [[ ${DURHAM_ONLY:-false} != true ]] || { echo "::error::Choose only one refresh mode."; exit 1; }
  cmp refresh-cache/inventory-nc.json inventory-nc.json
  dated_report inventory-nc.json
  jq -e --slurpfile catalog nc-catalog.json '
    ($catalog[0] | INDEX(.nc_code)) as $products |
    all(.[]; .["bt.county"] == "Wake" and (.["bt.board"] // "Wake") == "Wake"
      and $products[.["bt.productId"]] != null)
  ' inventory-nc.json >/dev/null
  if [[ ${NC_BOARDS:-wake} == wake,durham ]]; then
    restore_durham "$watch"
  fi
  echo "Recovered completed NC stock. No providers queried."
  exit 0
fi

if [[ ${DURHAM_ONLY:-false} == true ]]; then
  jq -e 'length > 0 and all(.[]; .["bt.county"] == "Wake" and (.["bt.board"] // "Wake") == "Wake")' deploy/inventory-nc.json >/dev/null
  cp deploy/inventory-nc.json .
fi

if [[ ${NC_BOARDS:-wake} == wake,durham ]]; then
  # This copy may be newer than the published pair after a Wake or VA failure.
  if [[ -f refresh-cache/inventory-durham.json ]]; then
    cp refresh-cache/inventory-durham.json inventory-durham.json
    [[ -s refresh-cache/durham-history.jsonl ]] || { echo "::error::Missing Durham history."; exit 1; }
  fi
  if ./bin/tracker -va=false -nc-boards durham -nc-products nc-catalog.json \
      -nc-watch "$watch" -output-nc inventory-durham.json -nc-history-dir refresh-cache; then
    watch_from_history "$watch" > durham-watch.json
    cp inventory-durham.json durham-watch.json refresh-cache/
    jq -r 'group_by(.status)[] | "Durham \(.[0].status): \(length)"' durham-watch.json
  else
    if [[ ${DURHAM_ONLY:-false} == true ]]; then exit 1; fi
    echo "::warning::Durham unavailable. Preserving prior observations with original timestamps."
    if [[ -e refresh-cache/durham-watch.json || -e refresh-cache/inventory-durham.json ]]; then
      # The unsuccessful request may have used a different set of codes.
      saved_codes=$(jq -er 'map(.productId) | join(",")' refresh-cache/durham-watch.json)
      restore_durham "$saved_codes"
    fi
  fi
fi

# Existing stock clients require every row in inventory-nc.json to be Wake.
# Pages adds Durham as a separate small board snapshot with its own timestamps.
if [[ ${DURHAM_ONLY:-false} != true ]]; then
  ./bin/tracker -va=false -nc-boards wake -nc-products nc-catalog.json
fi
