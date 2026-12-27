#!/bin/bash
set -eu
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
cd "$tmp"
snapshot=snapshots/inventory-42
mkdir -p "$snapshot"

reject() {
  if bash "$root/scripts/stage-inventory.sh" >log 2>&1 || [[ -e deploy ]]; then
    echo "Unexpectedly staged $1"
    cat log
    exit 1
  fi
}

echo '[]' > "$snapshot/inventory-va.json"
reject 'missing region'
nc="$snapshot/inventory-nc.json"
for invalid in 'null' '[] []' '[{"bt.state":"NC"}]' '{'; do
  echo "$invalid" > "$nc"
  reject "$invalid"
done
for change in '.["bt.state"]="VA"' '.["bt.productId"]=" "' '.["bt.storeId"]=5' '.["bt.quantity"]=0.5' \
  '.["bt.board"]=1' '.["bt.mixedUse"]="false"' '.["bt.storeAddress"]=true' \
  '.["bt.sourceDate"]="2026-02-31"' '.["bt.sourceDate"]="2026-14-80"'; do
  jq ".[0] |= ($change)" "$root/test/new-inventory-nc.json" > "$nc"
  reject "$change"
done

jq '.[0] += {"bt.board":"New Hanover","bt.storeAddress":"Example","bt.mixedUse":true,"bt.sourceDate":"2026-10-25"}' "$root/test/new-inventory-nc.json" > "$nc"
echo '{}' > "$snapshot/inventory-checks.state"
MIN_RUN=43 reject 'older snapshot'
mkdir snapshots/inventory-41
reject 'multiple snapshots'
rmdir snapshots/inventory-41
echo '[{"nc_code":"00026"}]' > "$snapshot/nc-catalog.json"
MIN_RUN=42 bash "$root/scripts/stage-inventory.sh"
cmp "$nc" deploy/inventory-nc.json
cmp "$snapshot/inventory-va.json" deploy/inventory-va.json
[[ ! -e deploy/nc-catalog.json && ! -e deploy/inventory-checks.state ]]
