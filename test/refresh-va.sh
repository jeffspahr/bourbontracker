#!/bin/bash
# Replay the Virginia workflow's check without contacting a provider.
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
[[ "$*" == '-va -output-va inventory-va.json' ]] || exit 2
[[ -z ${REPORT:-} ]] || echo "$REPORT" > inventory-va.json
[[ ${DENIED:-} != true ]]
SH
chmod +x bin/tracker
good='[{"bt.state":"VA","bt.productId":"001111","bt.storeId":"3","bt.quantity":5,"@timestamp":"2026-12-30T00:00:00Z"}]'

# The workflow uploads a report only when this succeeds. NC files aren't needed.
if DENIED=true bash "$root/scripts/refresh-va.sh" >log 2>&1; then echo 'Accepted a refusal'; exit 1; fi
if DENIED=true REPORT=$good bash "$root/scripts/refresh-va.sh" >log 2>&1; then echo 'Accepted a partial scan'; exit 1; fi
for bad in '[]' 'not json' "${good/\"VA\"/\"NC\"}" "${good/:5/:0}"; do
  if REPORT=$bad bash "$root/scripts/refresh-va.sh" >log 2>&1; then echo "Accepted $bad"; exit 1; fi
done
REPORT=$good bash "$root/scripts/refresh-va.sh" | grep -q 'Virginia: 1 positive'
[[ $(cat inventory-va.json) == "$good" ]]
echo 'Virginia refresh checks passed'
