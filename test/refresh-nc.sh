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
    [[ $6 == -nc-watch && $7 == "$NC_WATCH" && $8 == -output-nc && $9 == inventory-durham.json && ${10} == -nc-history-dir && ${11} == refresh-cache ]]
    if [[ ${DENIED:-} == true ]]; then exit 1; fi
    if [[ -f inventory-durham.json ]]; then exit 0; fi
    cat > inventory-durham.json <<'JSON'
[{"bt.state":"NC","bt.board":"Durham","bt.county":"Durham","bt.productId":"18366","bt.productName":"B",
 "bt.storeId":"durham-store-7","bt.storeAddress":"7 Main","bt.storeurl":"https://www.durhamabc.com/stores/7",
 "geo.location":{"lat":36,"lon":-78.9},"bt.listingType":"Allocation","bt.quantity":8,"@timestamp":"2026-12-26T00:00:03Z"}]
JSON
    cat > refresh-cache/durham-history.jsonl <<'JSON'
{"productId":"18366","productName":"Previous","observedAt":"2026-12-25T23:00:00Z","status":"out_of_stock"}
{"productId":"00026","productName":"A </script><script>$&","observedAt":"2026-12-26T00:00:01Z","status":"not_listed"}
{"productId":"18366","productName":"B","observedAt":"2026-12-26T00:00:03Z","status":"stocked","stores":[{"id":"durham-store-7","quantity":8},{"id":"durham-store-8","quantity":0}]}
{"productId":"20195","productName":"C","observedAt":"2026-12-26T00:00:05Z","status":"out_of_stock"}
JSON
    ;;
  wake) echo '[{"bt.state":"NC","bt.county":"Wake","bt.productId":"00001","bt.storeId":"Wake address","bt.quantity":7}]' > inventory-nc.json ;;
  *) exit 2 ;;
esac
SH
chmod +x bin/tracker
export NC_BOARDS=wake,durham NC_WATCH=00026,18366,20195 DURHAM_ONLY=true
refresh() {
  bash "$root/scripts/refresh-nc.sh" && bash "$root/scripts/stage-inventory.sh" --check-refresh
}

bash "$root/scripts/stage-inventory.sh"
node "$root/scripts/new-hanover.cjs" --prepare "$snapshot"
if NC_BOARDS=durham refresh >log 2>&1 || [[ -e calls ]]; then echo 'Allowed removal of Wake'; exit 1; fi
for bad in '[]' '.[0]["@timestamp"]=null' '.[0]["@timestamp"]="2026-02-31T00:00:00Z"'; do
  jq "$bad" "$snapshot/inventory-va.json" > deploy/inventory-va.json
  if refresh >log 2>&1 || [[ -e calls ]]; then echo 'Accepted invalid retained VA'; exit 1; fi
done
cp "$snapshot/inventory-va.json" deploy/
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
cp static/inventory-va.json deploy/
cp durham-watch.json first-watch.json
cp refresh-cache/durham-history.jsonl first-history.jsonl
rm inventory-durham.json durham-watch.json
if CACHED_ONLY=true refresh >log 2>&1; then echo 'Combined incompatible modes'; exit 1; fi
export DURHAM_ONLY=false
# Recovery must use the completed NC scan, preserve Virginia and make zero requests.
jq '.[0]["bt.quantity"]=9' "$snapshot/inventory-nc.json" > refresh-cache/inventory-nc.json
cp refresh-cache/inventory-nc.json .
echo '[{"nc_code":"00001"}]' > nc-catalog.json
cp -R refresh-cache before
CACHED_ONLY=true refresh
cmp inventory-nc.json before/inventory-nc.json
cmp inventory-va.json "$snapshot/inventory-va.json"
cmp durham-watch.json first-watch.json
cmp inventory-durham.json first-stock.json
diff -r before refresh-cache
rm inventory-durham.json durham-watch.json
rm refresh-cache/durham-watch.json
if CACHED_ONLY=true refresh >log 2>&1; then echo 'Recovered incomplete Durham'; exit 1; fi
jq '.[1].status="out_of_stock"' first-watch.json > refresh-cache/durham-watch.json
if CACHED_ONLY=true refresh >log 2>&1; then echo 'Recovered inconsistent Durham'; exit 1; fi
cp first-watch.json refresh-cache/durham-watch.json
# A product can remain in stock when a store is missing or a count is wrong.
for bad in '.[0]["bt.quantity"]=9' '.[0]["bt.mixedUse"]=true'; do
  jq "$bad" first-stock.json > refresh-cache/inventory-durham.json
  if CACHED_ONLY=true refresh >log 2>&1; then echo "Accepted changed Durham counts $bad"; exit 1; fi
  grep -Fq 'Durham history and store counts disagree' log
done
cp first-stock.json refresh-cache/inventory-durham.json
jq -c 'if .status == "stocked" then .stores[1].quantity=3 else . end' first-history.jsonl > refresh-cache/durham-history.jsonl
if CACHED_ONLY=true refresh >log 2>&1; then echo 'Ignored a positive Durham store'; exit 1; fi
head -n 2 first-history.jsonl > refresh-cache/durham-history.jsonl
if CACHED_ONLY=true refresh >log 2>&1; then echo 'Accepted truncated Durham history'; exit 1; fi
cp first-history.jsonl refresh-cache/durham-history.jsonl
if NC_WATCH=18366 CACHED_ONLY=true refresh >log 2>&1; then echo 'Recovered a different watch'; exit 1; fi
echo '[{"nc_code":"00002"}]' > nc-catalog.json
if CACHED_ONLY=true refresh >log 2>&1; then echo 'Recovered Wake with a mismatched catalog'; exit 1; fi
echo '[{"nc_code":"00001"}]' > nc-catalog.json
jq '.[0]["bt.county"]="Durham"' before/inventory-nc.json > refresh-cache/inventory-nc.json
cp refresh-cache/inventory-nc.json .
if CACHED_ONLY=true refresh >log 2>&1; then echo 'Recovered wrong county'; exit 1; fi
jq 'del(.[0]["bt.storeId"])' before/inventory-nc.json > refresh-cache/inventory-nc.json
cp refresh-cache/inventory-nc.json .
if CACHED_ONLY=true refresh >log 2>&1; then echo 'Recovered stock without a store'; exit 1; fi
grep -Fq 'invalid ./inventory-nc.json' log
cp before/inventory-nc.json refresh-cache/
cp before/inventory-nc.json .
[[ $(wc -l < calls) -eq 1 ]]
rm inventory-durham.json durham-watch.json
refresh
cmp inventory-va.json "$snapshot/inventory-va.json"
cmp durham-watch.json first-watch.json
cmp refresh-cache/durham-history.jsonl first-history.jsonl
jq -e 'length == 1 and .[0]["bt.quantity"] == 7' inventory-nc.json >/dev/null
rm inventory-durham.json durham-watch.json
# An interrupted check may have requested a different watch. Keep the last
# complete watch, and reject it if a store no longer matches its history.
NC_WATCH=18366 DENIED=true refresh
cmp durham-watch.json first-watch.json
cmp refresh-cache/durham-history.jsonl first-history.jsonl
cmp inventory-durham.json first-stock.json
jq -e 'length == 1 and .[0]["bt.county"] == "Wake"' inventory-nc.json >/dev/null
rm inventory-durham.json durham-watch.json
jq -c 'if .status == "stocked" then .stores[1].quantity=3 else . end' first-history.jsonl > refresh-cache/durham-history.jsonl
if DENIED=true refresh >log 2>&1; then echo 'Published a partial Durham fallback'; exit 1; fi
grep -Fq 'Durham history and store counts disagree' log
cp first-history.jsonl refresh-cache/durham-history.jsonl
rm -f inventory-durham.json durham-watch.json
NC_BOARDS=wake NC_WATCH= refresh
[[ ! -f durham-watch.json ]]
jq -e 'length == 1 and .[0]["bt.county"] == "Wake"' inventory-nc.json >/dev/null
echo 'NC refresh, offline recovery, Virginia retention, provider stop and rollback passed.'
