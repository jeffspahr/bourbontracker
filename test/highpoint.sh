#!/bin/bash
# Exercise an offline import, ordinary carry-forward and Pages publication.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$root"
go build -o "$tmp/bin/highpoint-import" ./cmd/highpoint-import
cd "$tmp"
snapshot=snapshots/inventory-7
mkdir -p "$snapshot" deploy
cp "$root/test/new-inventory-nc.json" "$snapshot/inventory-nc.json"
echo '[]' > "$snapshot/inventory-va.json"
echo '[]' > "$snapshot/inventory-durham.json"
echo '[{"productId":"17720","productName":"Bottle","status":"not_listed","observedAt":"2025-11-04T01:02:03Z"}]' > "$snapshot/durham-watch.json"
codes=$(cat "$root/cmd/tracker/durham-watch.txt")
jq -n --arg codes "$codes" '$codes|split(",")|map({nc_code:.,brand_name:"Bottle",size:".75L",listing_type:"Listed"})' > "$snapshot/nc-catalog.json"
hp=(high-point-history.jsonl highpoint-watch.json inventory-highpoint.json)
prepare() { bash "$root/scripts/prepare-highpoint.sh"; }
validate() { bash "$root/scripts/stage-inventory.sh" --check-refresh; }
reject() {
  if "$@" >error.log 2>&1; then echo "Expected rejection: $*"; exit 1; fi
}
# A release with no High Point data should still work.
prepare
[[ ! -e highpoint-watch.json ]]
HIGHPOINT_ENABLED=true reject prepare
reject node "$root/scripts/highpoint.cjs" "$snapshot" --due
header='observed_at,NC Code,Description,Bottle Size (L),Retail Price,Wendover Ave,Fairfield Rd,Parris Ave,Gate City Blvd,English Rd,Skeet Club Rd,Brookridge Lane,result'
first=2025-12-01T01:02:03Z
{
  echo "$header"
  for code in ${codes//,/ }; do
    if [[ $code == 17720 ]]; then
      echo "$first,$code,Bottle,0.750,\$49.95,4,0,3,0,0,0,0,reported"
    else
      echo "$first,$code,,,,,,,,,,,no_match"
    fi
  done
} > capture.csv
export HIGHPOINT_ONLY=true HIGHPOINT_CSV
HIGHPOINT_CSV=$(cat capture.csv)
DURHAM_ONLY=true reject prepare
CACHED_ONLY=true reject prepare
HIGHPOINT_CSV="$(head -n 2 capture.csv)" reject prepare
prepare
validate
for f in "$snapshot"/*.json; do cmp "$f" "${f##*/}"; done
[[ ! -e refresh-cache && ! -e inventory-checks.state ]]
jq -e 'length==15 and (map(select(.status=="no_exact_match"))|length)==14' highpoint-watch.json >/dev/null
jq -e 'length==2 and (map(.["bt.quantity"])|add)==7' inventory-highpoint.json >/dev/null

# A fresh workspace on a scheduled run must carry the original bytes.
cp "${hp[@]}" "$snapshot/"
export HIGHPOINT_ENABLED=true
node "$root/scripts/highpoint.cjs" "$snapshot" --due > due.tsv
[[ $(wc -l < due.tsv) -eq 15 ]]
grep -q $'^due\t2025-12-02T01:02:03.000Z\t17720\t' due.tsv
rm "${hp[@]}"
HIGHPOINT_ONLY=false HIGHPOINT_CSV='' prepare
for f in "${hp[@]}"; do cmp "$snapshot/$f" "$f"; done
prepare  # Same CSV replay.
for f in "${hp[@]}"; do cmp "$snapshot/$f" "$f"; done

# All three watchlists and a visible history file on the same deployment.
cp "$root/index.html" deploy/
node "$root/scripts/embed-watch.cjs" deploy/index.html --new-hanover
node "$root/scripts/embed-watch.cjs" deploy/index.html durham-watch.json
node "$root/scripts/highpoint.cjs" . deploy
python3 - "$root/reports/new-hanover.json" <<'PY'
import csv,json,re,sys
from pathlib import Path
html = Path("deploy/index.html").read_text()
for kind, rows in json.loads(Path(sys.argv[1]).read_text()).items():
    assert json.loads(re.search(r'id="newhanover-'+kind+r'">(.+?)</script>', html)[1]) == rows
for name, size in [("durham-watch",1), ("highpoint-watch",15), ("highpoint-stock",2)]:
    values = json.loads(re.search(r'id="'+name+r'">(.+?)</script>', html)[1])
    assert len(values) == size
with open("deploy/high-point-history.csv", newline="") as f:
    rows = list(csv.DictReader(f))
assert len(rows) == 15
for row in rows:
    counts = [v for k,v in row.items() if k.startswith('#')]
    assert counts == (['4','0','3','0','0','0','0'] if row['nc_code']=='17720' else ['']*7)
PY

# A product can remain stocked when one store count is missing or incorrect.
for bad in '.[0]["bt.quantity"]=8' '.[1:]' '.[1]=.[0]' '.[0]["@timestamp"]="2025-12-02T00:00:00Z"'; do
  jq "$bad" "$snapshot/inventory-highpoint.json" > inventory-highpoint.json
  reject validate
done
cp "$snapshot/inventory-highpoint.json" .
head -n 14 "$snapshot/high-point-history.jsonl" > high-point-history.jsonl
reject validate
cp "$snapshot/high-point-history.jsonl" .
mv "$snapshot/highpoint-watch.json" saved
reject prepare
HIGHPOINT_ONLY=false HIGHPOINT_CSV='' reject prepare
mv saved "$snapshot/highpoint-watch.json"

# An unmatched new search clears the old positive without inventing zeros.
HIGHPOINT_CSV=$(printf '%s\n%s' "$header" '2025-12-02T01:03:04Z,17720,,,,,,,,,,,no_match')
prepare
validate
jq -e 'length==0' inventory-highpoint.json >/dev/null
[[ $(wc -l < high-point-history.jsonl) -eq 16 ]]
head -n 15 high-point-history.jsonl | cmp - "$snapshot/high-point-history.jsonl"
echo 'High Point import, carry-forward, history, Pages and failure handling passed.'
