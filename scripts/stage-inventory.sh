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

mkdir deploy
if [[ ${R2_WEB:-false} != true ]]; then
  cp "${snapshots[0]}"/inventory-{va,nc}.json deploy/
fi
