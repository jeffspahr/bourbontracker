#!/bin/bash
# Replay production paths without contacting a provider.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
cd "$tmp"
mkdir -p bin refresh-cache snapshots/inventory-42
snapshot=snapshots/inventory-42
cat > "$snapshot/inventory-nc.json" <<'JSON'
[{"bt.state":"NC","bt.county":"Wake","bt.productId":"00001","bt.storeId":"Wake address","bt.quantity":4,"@timestamp":"2026-12-24T00:00:00Z"},
 {"bt.state":"NC","bt.board":"Durham","bt.productId":"18366","bt.storeId":"old","bt.quantity":9}]
JSON
echo '[{"bt.state":"VA","bt.productId":"001111","bt.storeId":"3","bt.quantity":5,"@timestamp":"2026-12-24T00:00:00Z"}]' > "$snapshot/inventory-va.json"
cat > bin/tracker <<'SH'
#!/bin/bash
set -euo pipefail
echo "$*" >> calls
[[ $1 == -va=false && $2 == -nc-boards ]]
case $3 in
  durham)
    [[ $6 == -nc-watch && $7 == 00026,18366,20195 && $8 == -output-nc && $9 == inventory-durham.json && ${10} == -nc-history-dir && ${11} == refresh-cache ]]
    if [[ ${DENIED:-} == true ]]; then exit 1; fi
    if [[ -f inventory-durham.json ]]; then exit 0; fi
    echo '[{"bt.state":"NC","bt.board":"Durham","bt.productId":"18366","bt.storeId":"7","bt.quantity":8}]' > inventory-durham.json
    cat > refresh-cache/durham-history.jsonl <<'JSON'
{"productId":"18366","productName":"Previous","observedAt":"2026-12-25T23:00:00Z","status":"out_of_stock"}
{"productId":"00026","productName":"A </script><script>$&","observedAt":"2026-12-26T00:00:01Z","status":"not_listed"}
{"productId":"18366","productName":"B","observedAt":"2026-12-26T00:00:03Z","status":"stocked","stores":[{"quantity":8}]}
{"productId":"20195","productName":"C","observedAt":"2026-12-26T00:00:05Z","status":"out_of_stock"}
JSON
    ;;
  wake) echo '[{"bt.state":"NC","bt.county":"Wake","bt.productId":"00001","bt.storeId":"Wake address","bt.quantity":7}]' > inventory-nc.json ;;
  *) exit 2 ;;
esac
SH
chmod +x bin/tracker
export NC_BOARDS=wake,durham NC_WATCH=00026,18366,20195 DURHAM_ONLY=true
refresh() { bash "$root/scripts/refresh-nc.sh"; }

if NC_BOARDS=durham refresh >log 2>&1 || [[ -e calls ]]; then echo 'Allowed removal of Wake'; exit 1; fi
refresh
[[ $(wc -l < calls) -eq 1 ]]
cmp inventory-va.json "$snapshot/inventory-va.json"
jq -se '.[0][0] == .[1][0] and (.[1] | length) == 2 and .[1][1]["bt.quantity"] == 8' "$snapshot/inventory-nc.json" inventory-nc.json >/dev/null
jq -e 'length == 3 and .[1].status == "stocked" and .[1].productName == "B" and .[1].stores == null' durham-watch.json >/dev/null

echo '<script type="application/json" id="durham-watch">[]</script>' > index.html
node "$root/scripts/embed-watch.cjs" index.html durham-watch.json
grep -Fq '\u003c/script>\u003cscript>$&' index.html
if grep -q '</script><script>' index.html; then exit 1; fi
cp durham-watch.json first-watch.json
cp refresh-cache/durham-history.jsonl first-history.jsonl
rm inventory-durham.json durham-watch.json
export DURHAM_ONLY=false
refresh
cmp durham-watch.json first-watch.json
cmp refresh-cache/durham-history.jsonl first-history.jsonl
jq -e 'length == 2 and .[0]["bt.quantity"] == 7' inventory-nc.json >/dev/null
rm inventory-durham.json durham-watch.json
DENIED=true refresh
cmp durham-watch.json first-watch.json
cmp refresh-cache/durham-history.jsonl first-history.jsonl
jq -e 'length == 2 and .[1]["bt.quantity"] == 8' inventory-nc.json >/dev/null
rm inventory-durham.json durham-watch.json
NC_BOARDS=wake NC_WATCH= refresh
[[ ! -f durham-watch.json ]]
jq -e 'length == 1 and .[0]["bt.county"] == "Wake"' inventory-nc.json >/dev/null
echo 'Durham rollout, watchlist embedding, cache reuse, provider stop and rollback passed.'
