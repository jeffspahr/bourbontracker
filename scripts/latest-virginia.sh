#!/bin/bash
# Put the newest Virginia report into the downloaded NC release. Each region has
# its own workflow. Prints the Virginia run number, or 0 before its first report.
set -euo pipefail
shopt -s nullglob
snapshots=(snapshots/inventory-*)
if [[ ${#snapshots[@]} != 1 || ! ${snapshots[0]} =~ ^snapshots/inventory-[0-9]+$ ]]; then
  echo "::error::Expected a single numbered inventory release." >&2
  exit 1
fi

latest=$(gh run list --repo "$GITHUB_REPOSITORY" --workflow refresh-virginia.yml \
  --branch main --status success --limit 1 --json databaseId,number \
  --jq '.[0] // {databaseId: 0, number: 0} | [.databaseId, .number] | @tsv')
read -r id number <<< "$latest"
[[ "$id" =~ ^[0-9]+$ && "$number" =~ ^[0-9]+$ ]] || exit 1
if [[ $number -lt ${MIN_VIRGINIA:-0} ]]; then
  echo "::error::Expected Virginia refresh $MIN_VIRGINIA or later." >&2
  exit 1
fi
if [[ $number != 0 ]]; then
  expired=$(gh api "repos/$GITHUB_REPOSITORY/actions/runs/$id/artifacts?name=virginia-report" \
    --jq '.artifacts | if length == 0 then true else (max_by(.created_at) | .expired) end')
  if [[ $expired == true ]]; then
    # Every NC release already carries the Virginia report that was newest at the time.
    echo "::warning::The last Virginia report expired. Using the copy in the NC release." >&2
  else
    temp=$(mktemp -d)
    trap 'rm -r "$temp"' EXIT
    gh run download "$id" --repo "$GITHUB_REPOSITORY" --name virginia-report --dir "$temp" >&2
    cp "$temp/inventory-va.json" "${snapshots[0]}/inventory-va.json"
    echo "Using Virginia stock from its refresh $number." >&2
  fi
fi
echo "$number"
