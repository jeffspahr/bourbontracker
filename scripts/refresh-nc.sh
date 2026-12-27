#!/bin/bash
# A Durham interruption must never trigger another board scan or remove Wake.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
case "${NC_BOARDS:-wake}" in
  wake) [[ ${DURHAM_ONLY:-false} != true && -z ${NC_WATCH:-} ]] || {
    echo "::error::Enable wake,durham for a Durham watchlist."
    exit 1
  } ;;
  wake,durham) ;;
  *) echo "::error::Production NC_BOARDS must be wake or wake,durham."; exit 1 ;;
esac

if [[ ${DURHAM_ONLY:-false} == true && ${CACHE_ONLY:-false} == true ]]; then
  echo "::error::Choose either a Durham check or a saved release."
  exit 1
fi

if [[ ${DURHAM_ONLY:-false} == true || ${CACHE_ONLY:-false} == true || ${VA_PAUSED:-false} == true ]]; then
  # Keep the consumer contract, including every original VA timestamp.
  bash "$root/scripts/stage-inventory.sh"
  jq -er '
    def timestamp: .["@timestamp"] | sub("\\.[0-9]+Z$";"Z");
    if length > 0 and all(.[]; timestamp as $t |
      ($t | fromdateiso8601 | todateiso8601) == $t)
    then "::warning::Using saved Virginia inventory. Last checked " + (map(timestamp) | max)
    else error("Missing or undated Virginia snapshot") end
  ' deploy/inventory-va.json
  cp deploy/inventory-va.json .
fi
if [[ ${DURHAM_ONLY:-false} == true ]]; then
  jq -e 'length > 0 and all(.[]; .["bt.county"] == "Wake" and (.["bt.board"] // "Wake") == "Wake")' deploy/inventory-nc.json >/dev/null
  cp deploy/inventory-nc.json .
fi

# Publish only the latest evidence for each active code. Earlier observations,
# including products removed from the watch, stay in the history file.
watch_from_history() {
  jq -enc --arg codes "$watch" --slurpfile stock inventory-durham.json '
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

if [[ ${CACHE_ONLY:-false} == true ]]; then
  cmp refresh-cache/inventory-nc.json inventory-nc.json
  cmp refresh-cache/nc-catalog.json nc-catalog.json
  jq -e --slurpfile catalog nc-catalog.json '
    ($catalog[0] | INDEX(.nc_code)) as $products |
    length > 0 and all(.[]; .["bt.county"] == "Wake" and (.["bt.board"] // "Wake") == "Wake"
      and (.["bt.storeId"] | test("\\S")) and $products[.["bt.productId"]] != null
      and (.["@timestamp"] | sub("\\.[0-9]+Z$";"Z") | (fromdateiso8601 | todateiso8601) == .))
  ' inventory-nc.json >/dev/null
  if [[ ${NC_BOARDS:-wake} == wake,durham ]]; then
    watch=${NC_WATCH:-$(cat "$root/cmd/tracker/durham-watch.txt")}
    cp refresh-cache/inventory-durham.json .
    watch_from_history > durham-watch.json
    cmp refresh-cache/durham-watch.json durham-watch.json
    node -e 'require(process.argv[1])("durham-watch.json")' "$root/scripts/embed-watch.cjs"
  fi
  echo "Validated completed NC scan. No provider checks requested."
  exit 0
fi

if [[ ${NC_BOARDS:-wake} == wake,durham ]]; then
  watch=${NC_WATCH:-$(cat "$root/cmd/tracker/durham-watch.txt")}
  # This copy may be newer than the published pair after a Wake or VA failure.
  if [[ -f refresh-cache/inventory-durham.json ]]; then
    cp refresh-cache/inventory-durham.json inventory-durham.json
    [[ -s refresh-cache/durham-history.jsonl ]] || { echo "::error::Missing Durham history."; exit 1; }
  fi
  if ./bin/tracker -va=false -nc-boards durham -nc-products nc-catalog.json \
      -nc-watch "$watch" -output-nc inventory-durham.json -nc-history-dir refresh-cache; then
    cp inventory-durham.json refresh-cache/
    watch_from_history > durham-watch.json
    cp durham-watch.json refresh-cache/
    jq -r 'group_by(.status)[] | "Durham \(.[0].status): \(length)"' durham-watch.json
  else
    if [[ ${DURHAM_ONLY:-false} == true ]]; then exit 1; fi
    echo "::warning::Durham unavailable. Preserving prior observations with original timestamps."
    if [[ -s refresh-cache/durham-watch.json ]]; then cp refresh-cache/durham-watch.json .; fi
  fi
fi

# Existing stock clients require every row in inventory-nc.json to be Wake.
# Pages adds Durham as a separate small board snapshot with its own timestamps.
if [[ ${DURHAM_ONLY:-false} != true ]]; then
  ./bin/tracker -va=false -nc-boards wake -nc-products nc-catalog.json
fi
