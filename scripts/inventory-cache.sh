#!/bin/bash
# Keep the last complete NC result and access stops outside the published pair.
# Run only in a fresh checkout, before any board request and after collection.
set -euo pipefail

can_bootstrap() {
  # A missing artifact after rollout can mean lost restrictions, not first use.
  [[ $GITHUB_RUN_ATTEMPT == 1 ]] || return 1
  if [[ $GITHUB_RUN_NUMBER == 1 ]]; then
    return
  fi
  local previous
  previous=$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/inventory-refresh.yml/runs?branch=main&status=completed&per_page=1" |
    jq -er '.workflow_runs[0].id') || return 1
  [[ $previous =~ ^[1-9][0-9]*$ ]] || return 1
  # The pre-cache workflow used a single combined tracker step.
  gh api "repos/$GITHUB_REPOSITORY/actions/runs/$previous/jobs?per_page=10" |
    jq -e 'any(.jobs[].steps[]; .name == "Run tracker (VA + Wake County)")' >/dev/null
}

restore_cache() {
  mkdir refresh-cache
  # Query by artifact, including failed runs and prior attempts of this run.
  # Searching each workflow run individually is expensive on first deployment.
  local run
  run=$(gh api "repos/$GITHUB_REPOSITORY/actions/artifacts?name=inventory-checks&per_page=100" |
    jq -er --arg repo "$GITHUB_REPOSITORY_ID" '
      if .artifacts == [] and .total_count == 0 then "initial"
      else
        .artifacts | map(select(.name == "inventory-checks" and
          .workflow_run.head_branch == "main" and
          (.workflow_run.repository_id | tostring) == $repo and
          (.workflow_run.head_repository_id | tostring) == $repo))
        | max_by(.created_at, .id) | select(.expired == false) | .workflow_run.id
      end')
  if [[ $run == initial ]]; then
    if ! can_bootstrap; then
      echo "::error::Refresh cache missing. Recover saved access restrictions before checking providers."
      exit 1
    fi
    echo 'No prior refresh cache. Using the last successful snapshot if available.'
    echo '{}' > inventory-checks.state
    return
  fi
  [[ $run =~ ^[1-9][0-9]*$ ]]
  gh api "repos/$GITHUB_REPOSITORY/actions/runs/$run" |
    jq -e '.path == ".github/workflows/inventory-refresh.yml" and
      .head_branch == "main" and (.event == "schedule" or .event == "workflow_dispatch")' >/dev/null
  gh run download "$run" --repo "$GITHUB_REPOSITORY" --name inventory-checks --dir refresh-cache
  [[ -s refresh-cache/inventory-checks.state ]]
  cp refresh-cache/inventory-checks.state .
  echo "Restored inventory checks from run $run."
}

save_cache() {
  # A failed NC attempt must not overwrite a previously usable stock/catalog pair.
  # Manual releases can deliberately reuse older published Wake rows.
  if [[ $1 == success && ${DURHAM_ONLY:-false} != true && ${CACHE_ONLY:-false} != true ]]; then
    cp inventory-nc.json nc-catalog.json refresh-cache/
  fi
  cp inventory-checks.state refresh-cache/
}

case "$1" in
  restore) restore_cache ;;
  save) save_cache "$2" ;;
  *) exit 2 ;;
esac
