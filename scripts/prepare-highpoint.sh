#!/bin/bash
# Reuse the last complete High Point report. An explicit CSV is an offline
# import, never a reason to check the other boards or change their caches.
set -euo pipefail
shopt -s nullglob
snapshots=(snapshots/inventory-*)
if [[ ${#snapshots[@]} != 1 || ! ${snapshots[0]} =~ ^snapshots/inventory-[0-9]+$ ]]; then
  echo "::error::Expected a single numbered inventory release."
  exit 1
fi
previous=${snapshots[0]}
here=$(cd "$(dirname "$0")/.." && pwd)
# Validate the prior release before making any provider requests or copying files.
node "$here/scripts/highpoint.cjs" "$previous"
files=(high-point-history.jsonl highpoint-watch.json inventory-highpoint.json)
for name in "${files[@]}"; do
  if [[ -e "$previous/$name" ]]; then cp "$previous/$name" .; fi
done

if [[ ${HIGHPOINT_ONLY:-false} != true ]]; then
  [[ -z ${HIGHPOINT_CSV:-} ]] || { echo "::error::Unexpected High Point input."; exit 1; }
  exit 0
fi
if [[ -z ${HIGHPOINT_CSV:-} || ${CACHED_ONLY:-false} == true || ${DURHAM_ONLY:-false} == true ]]; then
  echo "::error::Submit a High Point capture by itself."
  exit 1
fi

cp "$previous"/{inventory-nc.json,inventory-va.json,nc-catalog.json} .
for name in durham-watch.json inventory-durham.json; do
  if [[ -f "$previous/$name" ]]; then cp "$previous/$name" .; fi
done
capture=$(mktemp)
trap 'rm -f "$capture"' EXIT
printf '%s\n' "$HIGHPOINT_CSV" > "$capture"
./bin/highpoint-import -watch-file "$here/cmd/tracker/durham-watch.txt" \
  -nc-products nc-catalog.json -out-dir . "$capture"
echo "High Point observations imported. No providers queried."
