#!/bin/bash
# Replay the Virginia step without contacting a provider.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
cd "$tmp"
mkdir bin
# macOS has no timeout command. The hosted runner does.
timeout() { shift; "$@"; }
export -f timeout
cat > bin/tracker <<'SH'
#!/bin/bash
[[ "$*" == '-va -output-va inventory-va.new.json' ]] || exit 2
[[ -z ${REPORT:-} ]] || echo "$REPORT" > inventory-va.new.json
[[ ${DENIED:-} != true ]]
SH
chmod +x bin/tracker
echo '[{"bt.state":"NC","bt.county":"Wake","bt.productId":"00001","bt.storeId":"A","bt.quantity":4}]' > inventory-nc.json
old='[{"bt.state":"VA","bt.productId":"001111","bt.storeId":"3","bt.quantity":5,"@timestamp":"2026-12-24T00:00:00Z"}]'
new=${old/24T/30T}
echo "$old" > inventory-va.json

DENIED=true bash "$root/scripts/refresh-va.sh"
[[ $(cat inventory-va.json) == "$old" ]]
for bad in '[]' 'not json' "${new/\"VA\"/\"NC\"}"; do
  REPORT=$bad bash "$root/scripts/refresh-va.sh" >log 2>&1
  grep -q 'Virginia unavailable' log
  [[ $(cat inventory-va.json) == "$old" && ! -e inventory-va.new.json && ! -e inventory-va.old.json ]]
done
REPORT=$new bash "$root/scripts/refresh-va.sh"
[[ $(cat inventory-va.json) == "$new" ]]
echo 'Virginia refresh checks passed'
