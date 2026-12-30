#!/bin/bash
# Check Virginia once. Any failure stops here without a report, so the last
# published one keeps its place and its dates. The tracker saves a refusal in
# inventory-checks.state and later runs honor it.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
timeout 45m ./bin/tracker -va -output-va inventory-va.json
# An empty report would replace good stock.
jq -e 'length > 0' inventory-va.json >/dev/null || { echo "::error::Virginia returned no stock."; exit 1; }
bash "$root/scripts/stage-inventory.sh" --check-virginia
echo "Virginia: $(jq length inventory-va.json) positive store counts."
