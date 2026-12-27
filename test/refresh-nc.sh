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
[{"bt.state":"NC","bt.county":"Wake","bt.productId":"00001","bt.storeId":"Wake address","bt.quantity":4,"@timestamp":"2026-12-24T00:00:00Z"}]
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
    echo '[{"bt.state":"NC","bt.board":"Durham","bt.productId":"18366","bt.storeId":"7","bt.quantity":8,"@timestamp":"2026-12-26T00:00:03Z"}]' > inventory-durham.json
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
cmp inventory-nc.json "$snapshot/inventory-nc.json"
jq -e 'length == 1 and .[0]["bt.quantity"] == 8' inventory-durham.json >/dev/null
jq -e 'length == 3 and .[1].status == "stocked" and .[1].productName == "B" and .[1].stores == null' durham-watch.json >/dev/null

echo '<script type="application/json" id="durham-watch">[]</script>' > template.html
echo '<script type="application/json" id="nc-board-stock">[]</script>' >> template.html
cp template.html index.html
node "$root/scripts/embed-watch.cjs" index.html durham-watch.json
grep -Fq '\u003c/script>\u003cscript>$&' index.html
if grep -q '</script><script>' index.html; then exit 1; fi
grep -Fq '"bt.board":"Durham"' index.html
cp inventory-durham.json first-stock.json
for bad in '. + .' '[]' '.[0]["bt.quantity"]=0' '.[0]["bt.board"]="Wake"' '.[0]["@timestamp"]="2020-01-01T01:15:00Z"'; do
  jq "$bad" first-stock.json > inventory-durham.json
  if node "$root/scripts/embed-watch.cjs" template.html durham-watch.json >log 2>&1; then
    echo "Accepted mismatched watch $bad"
    exit 1
  fi
done
cp first-stock.json inventory-durham.json
cp inventory-durham.json durham-watch.json "$snapshot/"
# Protected stock routes deliver the Wake/VA pair. Only the Durham data joins Pages.
mv deploy static
R2_WEB=true bash "$root/scripts/stage-inventory.sh"
[[ ! -e deploy/inventory-nc.json && ! -e deploy/inventory-va.json ]]
cp template.html deploy/index.html
node "$root/scripts/embed-watch.cjs" deploy/index.html "$snapshot/durham-watch.json"
cmp deploy/index.html index.html
cp durham-watch.json first-watch.json
cp refresh-cache/durham-history.jsonl first-history.jsonl
rm inventory-durham.json durham-watch.json
export DURHAM_ONLY=false
refresh
cmp durham-watch.json first-watch.json
cmp refresh-cache/durham-history.jsonl first-history.jsonl
jq -e 'length == 1 and .[0]["bt.quantity"] == 7' inventory-nc.json >/dev/null
rm inventory-durham.json durham-watch.json
DENIED=true refresh
cmp durham-watch.json first-watch.json
cmp refresh-cache/durham-history.jsonl first-history.jsonl
cmp inventory-durham.json first-stock.json
jq -e 'length == 1 and .[0]["bt.county"] == "Wake"' inventory-nc.json >/dev/null
rm inventory-durham.json durham-watch.json
NC_BOARDS=wake NC_WATCH= refresh
[[ ! -f durham-watch.json ]]
jq -e 'length == 1 and .[0]["bt.county"] == "Wake"' inventory-nc.json >/dev/null
echo 'Durham rollout, watchlist embedding, cache reuse, provider stop and rollback passed.'
