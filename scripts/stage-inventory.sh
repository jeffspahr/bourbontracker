#!/bin/bash
# Stage only a complete pair from the latest successful main refresh.
set -eo pipefail
shopt -s nullglob
snapshots=(snapshots/inventory-*)
if [[ ${#snapshots[@]} != 1 || ! ${snapshots[0]} =~ ^snapshots/inventory-[0-9]+$ ||
      ${snapshots[0]##*-} -lt ${MIN_RUN:-0} ]]; then
  echo "::error::Expected one inventory snapshot from refresh ${MIN_RUN:-0} or later."
  exit 1
fi

echo "Using inventory from ${snapshots[0]}"
for region in va nc; do
  file="${snapshots[0]}/inventory-$region.json"
  # Match fetchRegion in index.html. An empty array is a valid sold-out region.
  if ! jq -se --arg region "$region" '
    def identifier: type == "string" and test("\\S");
    def quantity: type == "number" and . > 0 and . <= 9007199254740991 and . == floor;
    ($region | ascii_upcase) as $state |
    length == 1 and (.[0] | type == "array" and all(.[];
      .["bt.state"] == $state and
      (.["bt.productName"] | . == null or type == "string") and
      (.["bt.productId"] | identifier) and (.["bt.storeId"] | identifier) and
      (.["bt.quantity"] | quantity)
    ))
  ' "$file" > /dev/null; then
    echo "::error::Missing or invalid $file"
    exit 1
  fi
done

mkdir deploy
cp "${snapshots[0]}"/inventory-{va,nc}.json deploy/
