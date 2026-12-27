#!/bin/bash
# Exercise the same working directory layout as an inventory refresh runner.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT

prepare() {
  bash "$root/scripts/prepare-inventory.sh"
}

start_run() {
  mkdir "$tmp/$1"
  cd "$tmp/$1"
  cat > nc-products.json <<'JSON'
[
  {"nc_code":"00001","brand_name":"Off report","listing_type":"Listed"},
  {"nc_code":"00002","brand_name":"Changed","listing_type":"Listed"}
]
JSON
}

start_run legacy
mkdir -p snapshots/inventory-42
echo '[]' > snapshots/inventory-42/inventory-va.json
cat > snapshots/inventory-42/inventory-nc.json <<'JSON'
[
  {"bt.state":"NC","bt.county":"Wake","bt.productId":"00001","bt.productName":"Off report","bt.listingType":"Listed","bt.quantity":4},
  {"bt.state":"NC","bt.county":"Durham","bt.board":"Durham","bt.productId":"00003","bt.productName":"Only in cache","bt.listingType":"Limited","bt.quantity":2}
]
JSON
if CACHED_ONLY=true prepare >log 2>&1; then echo 'Recovered without a completed NC scan'; exit 1; fi
prepare
cmp inventory-nc.json snapshots/inventory-42/inventory-nc.json
[[ ! -e inventory-va.json.previous && ! -e inventory-nc.json.previous ]]
jq -e 'map(.nc_code) == ["00001","00002","00003"]' nc-catalog.json >/dev/null

start_run unchanged
cp -R ../legacy/snapshots .
cp nc-products.json nc-report.json
prepare
cmp nc-catalog.json ../legacy/nc-catalog.json

start_run expansion
cp -R ../unchanged/snapshots .
cat > nc-report.json <<'JSON'
[
  {"nc_code":"00004","brand_name":"New","listing_type":"Barrel","total_available":0},
  {"nc_code":"00002","brand_name":"Updated","listing_type":"Allocation"}
]
JSON
prepare
jq -e 'map(.nc_code) == ["00001","00002","00003","00004"] and .[1].listing_type == "Allocation" and .[1].brand_name == "Updated"' nc-catalog.json >/dev/null

start_run later
mkdir -p snapshots/inventory-43
cp ../legacy/snapshots/inventory-42/inventory-*.json ../expansion/nc-catalog.json snapshots/inventory-43/
prepare
cmp nc-catalog.json ../expansion/nc-catalog.json

start_run updated
cp -R ../later/snapshots .
cat > nc-report.json <<'JSON'
[
  {"nc_code":"00001","brand_name":"Live","listing_type":"Christmas"},
  {"nc_code":"00005","brand_name":"Later addition","listing_type":"Barrel"}
]
JSON
prepare
jq -e 'map(.nc_code) == ["00001","00002","00003","00004","00005"] and .[0].listing_type == "Christmas" and .[1].listing_type == "Allocation"' nc-catalog.json >/dev/null

start_run cold
cp ../expansion/nc-report.json .
prepare
[[ ! -e inventory-nc.json ]]
jq -e 'map(.nc_code) == ["00001","00002","00004"]' nc-catalog.json >/dev/null

start_run truncated
cp -R ../later/snapshots .
jq '.[0:1]' ../expansion/nc-report.json > nc-report.json
prepare
cmp nc-catalog.json ../expansion/nc-catalog.json

start_run duplicate
jq '.[0] = .[1]' ../expansion/nc-report.json > nc-report.json
prepare
jq -e 'map(.nc_code) == ["00001","00002"]' nc-catalog.json >/dev/null

start_run ambiguous
mkdir -p snapshots/inventory-41 snapshots/inventory-42
if prepare >log 2>&1; then
  echo 'Accepted ambiguous snapshots'
  exit 1
fi

start_run corrupt
cp -R ../later/snapshots .
for invalid in 'null' '[]' '[{}]' '[{"nc_code":"00001"},{"nc_code":"00001"}]' \
    '[{"nc_code":"00001","brand_name":"Partial","listing_type":"Listed"}]'; do
  echo "$invalid" > snapshots/inventory-43/nc-catalog.json
  if prepare >log 2>&1; then
    echo "Accepted damaged previous catalog $invalid"
    exit 1
  fi
done

# Simulate the Actions cache lifecycle with no GitHub or board traffic.
mkdir -p "$tmp/bin"
export PATH="$tmp/bin:$PATH" GITHUB_REPOSITORY=sample/repo GITHUB_REPOSITORY_ID=17
export GITHUB_RUN_ATTEMPT=1 GITHUB_RUN_NUMBER=42
export fixtures="$tmp"
cat > "$tmp/bin/gh" <<'SH'
#!/bin/bash
set -euo pipefail
case "$*" in
  'api repos/sample/repo/actions/artifacts?name=inventory-checks&per_page=100')
    cat "$fixtures/artifacts"
    ;;
  'api repos/sample/repo/actions/workflows/inventory-refresh.yml/runs?branch=main&status=completed&per_page=1')
    echo '{"workflow_runs":[{"id":41}]}'
    ;;
  'api repos/sample/repo/actions/runs/41/jobs?per_page=10')
    cat "$fixtures/jobs"
    ;;
  'api repos/sample/repo/actions/runs/42')
    cat "$fixtures/run"
    ;;
  'run download 42 --repo sample/repo --name inventory-checks --dir refresh-cache')
    cp "$fixtures/initial/refresh-cache/"* refresh-cache/
    ;;
  *) echo "Unexpected gh call: $*" >&2; exit 2 ;;
esac
SH
chmod +x "$tmp/bin/gh"
cache() {
  bash "$root/scripts/inventory-cache.sh" "$@"
}

start_run first
echo '{"artifacts":[],"total_count":0}' > "$tmp/artifacts"
GITHUB_RUN_NUMBER=1 cache restore
jq -e '. == {}' inventory-checks.state >/dev/null

start_run deleted
echo '{"jobs":[{"steps":[{"name":"Refresh Virginia"}]}]}' > "$tmp/jobs"
if cache restore >log 2>&1 || [[ -f inventory-checks.state ]]; then
  echo 'Forgot restrictions after cache deletion'
  exit 1
fi
grep -q 'Refresh cache missing' log

start_run initial
echo '{"jobs":[{"steps":[{"name":"Run tracker (VA + Wake County)"}]}]}' > "$tmp/jobs"
cache restore
jq -e '. == {}' inventory-checks.state >/dev/null
cp ../expansion/{inventory-nc,nc-catalog}.json .
# NC completes but the Virginia rules check fails. No VA result can be staged.
echo '{"Virginia":{"stop":{"host":"example.test","status":403,"stage":"robots.txt"}}}' > inventory-checks.state
cache save success
[[ ! -e refresh-cache/inventory-va.json ]]
if bash "$root/scripts/stage-inventory.sh" >log 2>&1; then
  echo 'Staged an incomplete refresh'
  exit 1
fi

# A failed run or the previous attempt of the same run must still be usable.
cat > "$tmp/artifacts" <<'JSON'
{"total_count":3,"artifacts":[
  {"name":"inventory-checks","expired":false,"created_at":"2026-12-25T00:00:00Z","workflow_run":{"id":41,"repository_id":17,"head_repository_id":17,"head_branch":"main"}},
  {"name":"inventory-checks","expired":false,"created_at":"2026-12-26T00:00:00Z","workflow_run":{"id":42,"repository_id":17,"head_repository_id":17,"head_branch":"main"}},
  {"name":"inventory-checks","expired":false,"created_at":"2026-12-27T00:00:00Z","workflow_run":{"id":43,"repository_id":17,"head_repository_id":18,"head_branch":"main"}}
]}
JSON
echo '{"path":".github/workflows/inventory-refresh.yml","head_branch":"main","event":"schedule"}' > "$tmp/run"
start_run retry
GITHUB_RUN_ATTEMPT=2 cache restore
cmp inventory-checks.state ../initial/inventory-checks.state
cp -R ../legacy/snapshots .
cp ../legacy/nc-products.json nc-report.json
CACHED_ONLY=true prepare
cmp inventory-nc.json ../initial/inventory-nc.json
cmp nc-catalog.json ../initial/nc-catalog.json
rm nc-report.json
prepare
cmp inventory-nc.json ../initial/inventory-nc.json
cmp nc-catalog.json ../initial/nc-catalog.json
# A later NC failure preserves both the older good files and the new stop.
echo '[]' > inventory-nc.json
echo '[]' > nc-catalog.json
jq '.Durham.stop = {"host":"second.test","status":403,"stage":"data"}' ../initial/inventory-checks.state > inventory-checks.state
cache save failure
cmp refresh-cache/inventory-nc.json ../initial/inventory-nc.json
cmp refresh-cache/nc-catalog.json ../initial/nc-catalog.json
cmp refresh-cache/inventory-checks.state inventory-checks.state
# A successful partial refresh must still preserve the latest completed Wake work.
DURHAM_ONLY=true cache save success
cmp refresh-cache/inventory-nc.json ../initial/inventory-nc.json
cmp refresh-cache/nc-catalog.json ../initial/nc-catalog.json

for broken in missing-stock missing-catalog malformed-stock; do
  start_run "$broken"
  cache restore
  cp -R ../legacy/snapshots .
  case $broken in
    missing-stock) rm refresh-cache/inventory-nc.json ;;
    missing-catalog) rm refresh-cache/nc-catalog.json ;;
    malformed-stock) echo '[{"bt.state":"VA"}]' > refresh-cache/inventory-nc.json ;;
  esac
  if prepare >log 2>&1; then
    echo "Accepted damaged cache: $broken"
    exit 1
  fi
done

cp "$tmp/run" "$tmp/valid-run"
for broken in state-missing wrong-event expired list-error; do
  start_run "$broken"
  cp "$tmp/valid-run" "$tmp/run"
  case $broken in
    state-missing) mv ../initial/refresh-cache/inventory-checks.state "$tmp/state" ;;
    wrong-event)
      echo '{"path":".github/workflows/inventory-refresh.yml","head_branch":"main","event":"pull_request"}' > "$tmp/run"
      ;;
    expired) echo '{"total_count":1,"artifacts":[{"name":"inventory-checks","expired":true,"workflow_run":{"id":42,"head_branch":"main","repository_id":17,"head_repository_id":17}}]}' > "$tmp/artifacts" ;;
    list-error) rm "$tmp/artifacts" ;;
  esac
  if cache restore >log 2>&1 || [[ -f inventory-checks.state ]]; then
    echo "Restored untrusted state: $broken"
    exit 1
  fi
  if [[ $broken == state-missing ]]; then
    mv "$tmp/state" ../initial/refresh-cache/inventory-checks.state
  fi
done
