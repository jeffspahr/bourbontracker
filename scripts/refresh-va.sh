#!/bin/bash
# Check Virginia once, after the NC reports are complete. Any failure keeps the
# last published Virginia report and its dates, and never blocks the NC update.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
keep() {
  rm -f inventory-va.new.json
  echo "::warning::Virginia unavailable. Keeping the last published observations with their original dates."
  exit 0
}

# The tracker saves a refusal in inventory-checks.state and later runs honor it.
timeout 45m ./bin/tracker -va -output-va inventory-va.new.json || keep
# An empty report would replace good stock and stop the next refresh.
jq -e 'length > 0' inventory-va.new.json >/dev/null || keep
cp inventory-va.json inventory-va.old.json
mv inventory-va.new.json inventory-va.json
if ! bash "$root/scripts/stage-inventory.sh" --check-refresh; then
  mv inventory-va.old.json inventory-va.json
  keep
fi
rm inventory-va.old.json
echo "Virginia: $(jq length inventory-va.json) positive store counts."
