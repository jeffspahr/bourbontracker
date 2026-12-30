#!/bin/bash
# Combine separately refreshed regions with no GitHub or board traffic.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
cd "$tmp"
mkdir -p bin snapshots/inventory-42 report
export PATH="$tmp/bin:$PATH" GITHUB_REPOSITORY=sample/repo GITHUB_REPOSITORY_ID=17 fixtures="$tmp"
cat > bin/gh <<'SH'
#!/bin/bash
set -euo pipefail
jq_filter=${!#}
case "$*" in
  'run list --repo sample/repo --workflow refresh-virginia.yml --branch main --status success --limit 1 --json databaseId,number --jq '*)
    jq -r "$jq_filter" "$fixtures/runs" ;;
  'api repos/sample/repo/actions/runs/900/artifacts?name=virginia-report --jq '*)
    jq -r "$jq_filter" "$fixtures/reports" ;;
  'run download 900 --repo sample/repo --name virginia-report --dir '*) cp "$fixtures/report/"* "$jq_filter/" ;;
  'api repos/sample/repo/actions/artifacts?name=virginia-checks&per_page=100') cat "$fixtures/virginia" ;;
  'api repos/sample/repo/actions/artifacts?name=inventory-checks&per_page=100') cat "$fixtures/shared" ;;
  'api repos/sample/repo/actions/runs/50') echo '{"path":".github/workflows/inventory-refresh.yml","head_branch":"main","event":"schedule"}' ;;
  'api repos/sample/repo/actions/runs/60') echo '{"path":".github/workflows/refresh-virginia.yml","head_branch":"main","event":"schedule"}' ;;
  'run download 50 --repo sample/repo --name inventory-checks --dir refresh-cache') echo '{"from":"shared"}' > refresh-cache/inventory-checks.state ;;
  'run download 60 --repo sample/repo --name virginia-checks --dir refresh-cache') echo '{"from":"virginia"}' > refresh-cache/inventory-checks.state ;;
  *) echo "Unexpected gh call: $*" >&2; exit 2 ;;
esac
SH
chmod +x bin/gh
latest() { bash "$root/scripts/latest-virginia.sh" 2>log; }
va=snapshots/inventory-42/inventory-va.json
echo '["carried"]' > "$va"
echo '["nc"]' > snapshots/inventory-42/inventory-nc.json
echo '["new"]' > report/inventory-va.json

echo '[]' > runs
[[ $(latest) == 0 && $(cat "$va") == '["carried"]' ]]
echo '[{"databaseId":900,"number":7}]' > runs
echo '{"artifacts":[{"created_at":"2026-12-30T00:00:00Z","expired":true}]}' > reports
[[ $(latest) == 7 && $(cat "$va") == '["carried"]' ]]
grep -q 'report expired' log
echo '{"artifacts":[{"created_at":"2026-12-30T00:00:00Z","expired":false}]}' > reports
[[ $(MIN_VIRGINIA=7 latest) == 7 && $(cat "$va") == '["new"]' ]]
[[ $(cat snapshots/inventory-42/inventory-nc.json) == '["nc"]' ]]
if MIN_VIRGINIA=8 latest; then echo 'Used an older Virginia refresh'; exit 1; fi
# A download error must not publish the older copy under the newer number.
mv report missing
if latest; then echo 'Ignored a failed download'; exit 1; fi
mv missing report
# GitHub removes expired artifacts from the list after a while.
echo '{"artifacts":[]}' > reports
echo '["carried"]' > "$va"
[[ $(latest) == 7 && $(cat "$va") == '["carried"]' ]]

# Virginia keeps its own access restrictions, starting from the shared copy once.
restore() {
  rm -rf refresh-cache inventory-checks.state
  CHECKS_ARTIFACT=virginia-checks GITHUB_RUN_NUMBER=$1 bash "$root/scripts/inventory-cache.sh" restore >log 2>&1
}
found() {
  echo "{\"total_count\":1,\"artifacts\":[{\"name\":\"$1\",\"expired\":$3,\"created_at\":\"2026-12-30T00:00:00Z\",\"workflow_run\":{\"id\":$2,\"repository_id\":17,\"head_repository_id\":17,\"head_branch\":\"main\"}}]}"
}
echo '{"artifacts":[],"total_count":0}' > virginia
found inventory-checks 50 false > shared
restore 1
grep -q shared inventory-checks.state
if restore 2 || [[ -e inventory-checks.state ]]; then echo 'Forgot Virginia restrictions'; exit 1; fi
found virginia-checks 60 false > virginia
restore 2
grep -q virginia inventory-checks.state
echo '{"saved":true}' > inventory-checks.state
CHECKS_ARTIFACT=virginia-checks bash "$root/scripts/inventory-cache.sh" save
grep -q saved refresh-cache/inventory-checks.state
found virginia-checks 60 true > virginia
if restore 3; then echo 'Restored expired restrictions'; exit 1; fi
echo '{"artifacts":[],"total_count":0}' > virginia
cp virginia shared
if restore 1; then echo 'Started Virginia without saved restrictions'; exit 1; fi
echo 'Separate region checks passed'
