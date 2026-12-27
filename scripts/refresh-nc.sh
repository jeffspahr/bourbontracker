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

if [[ ${DURHAM_ONLY:-false} == true ]]; then
  # Require a verified pair before making a single new lookup.
  bash "$root/scripts/stage-inventory.sh"
  jq -e 'length > 0 and all(.[]; .["bt.county"] == "Wake" and (.["bt.board"] // "Wake") == "Wake")' deploy/inventory-nc.json >/dev/null
  cp deploy/inventory-{nc,va}.json .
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
    # Publish only the latest evidence for the active codes. Carry the complete
    # history forward separately, including products removed from the watch.
    jq -enc --arg codes "$watch" '
      (reduce inputs as $item ({}; .[$item.productId] =
        ($item | {productId, productName, observedAt, status}))) as $history |
      ($codes | split(",") | map(gsub("^\\s+|\\s+$"; "")) | unique | map($history[.])) |
      if any(.[]; . == null) then error("missing Durham observation") else . end
    ' refresh-cache/durham-history.jsonl > durham-watch.json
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
