#!/bin/bash
# Check the assembled reports before upload. Only stage a numbered main snapshot.
set -eo pipefail
regions='va nc'
if [[ $# == 1 && $1 == --check-refresh ]]; then
  snapshot=.
elif [[ $# == 1 && $1 == --check-virginia ]]; then
  snapshot=.
  regions=va
elif [[ $# == 0 ]]; then
  shopt -s nullglob
  snapshots=(snapshots/inventory-*)
  if [[ ${#snapshots[@]} != 1 || ! ${snapshots[0]} =~ ^snapshots/inventory-[0-9]+$ ||
        ${snapshots[0]##*-} -lt ${MIN_RUN:-0} ]]; then
    echo "::error::Expected one inventory snapshot from refresh ${MIN_RUN:-0} or later."
    exit 1
  fi
  snapshot=${snapshots[0]}
  echo "Using inventory from $snapshot"
else
  echo 'Usage: stage-inventory.sh [--check-refresh|--check-virginia]' >&2
  exit 2
fi

for region in $regions; do
  file="$snapshot/inventory-$region.json"
  # Match fetchRegion in index.html. An empty array reports no positive counts.
  if ! jq -se --arg region "$region" '
    def identifier: type == "string" and test("\\S");
    def optionalText: . == null or type == "string";
    def sourceDate: . == null or (type == "string" and test("^[0-9]{4}-[0-9]{2}-[0-9]{2}$") and
      (try (strptime("%Y-%m-%d") | mktime | strftime("%Y-%m-%d")) catch null) == .);
    def quantity: type == "number" and . > 0 and . <= 9007199254740991 and . == floor;
    ($region | ascii_upcase) as $state |
    length == 1 and (.[0] | type == "array" and all(.[];
      .["bt.state"] == $state and
      (.["bt.productName"] | optionalText) and
      (.["bt.storeAddress"] | optionalText) and (.["bt.county"] | optionalText) and
      (.["bt.board"] | optionalText) and (.["bt.sourceDate"] | sourceDate) and
      (.["bt.mixedUse"] | . == null or type == "boolean") and
      (.["bt.productId"] | identifier) and (.["bt.storeId"] | identifier) and
      (.["bt.quantity"] | quantity)
    ))
  ' "$file" > /dev/null; then
    echo "::error::Missing or invalid $file"
    exit 1
  fi
done

[[ $regions != va ]] || exit 0

if [[ $snapshot == . ]]; then
  root=$(cd "$(dirname "$0")/.." && pwd)
  node -e 'require(process.argv[1]).durhamReport(".")' "$root/scripts/publish-stock.cjs"
  node "$root/scripts/highpoint.cjs" .
  node "$root/scripts/new-hanover.cjs" --check .
  exit 0
fi

mkdir deploy
if [[ ${R2_WEB:-false} != true ]]; then
  cp "$snapshot"/inventory-{va,nc}.json deploy/
fi
