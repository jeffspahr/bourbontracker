#!/bin/bash
# Carry forward both dated board reports. An explicit CSV is an offline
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

if [[ -n ${NEW_HANOVER_CSV:-} && -n ${HIGHPOINT_CSV:-} ]]; then
  echo "::error::Submit a single board at a time."
  exit 1
fi
if [[ ${IMPORT_ONLY:-false} == true ]]; then
  if [[ -z "${HIGHPOINT_CSV:-}${NEW_HANOVER_CSV:-}" || ${CACHED_ONLY:-false} == true || ${DURHAM_ONLY:-false} == true ]]; then
    echo "::error::Submit a dated capture by itself."
    exit 1
  fi
elif [[ -n "${HIGHPOINT_CSV:-}${NEW_HANOVER_CSV:-}" ]]; then
  echo "::error::Unexpected board input."
  exit 1
fi

node "$here/scripts/new-hanover.cjs" --prepare "$previous"
[[ ${IMPORT_ONLY:-false} == true ]] || exit 0

cp "$previous"/{inventory-nc.json,inventory-va.json,nc-catalog.json} .
for name in durham-watch.json inventory-durham.json; do
  if [[ -f "$previous/$name" ]]; then cp "$previous/$name" .; fi
done
[[ -n ${HIGHPOINT_CSV:-} ]] || exit 0
capture=$(mktemp)
trap 'rm -f "$capture"' EXIT
printf '%s\n' "$HIGHPOINT_CSV" > "$capture"
./bin/highpoint-import -watch-file "$here/cmd/tracker/durham-watch.txt" \
  -nc-products nc-catalog.json -out-dir . "$capture"
echo "High Point observations imported. No providers queried."
