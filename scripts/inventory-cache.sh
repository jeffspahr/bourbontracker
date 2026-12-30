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

# Virginia has its own workflow and its own copy, so a stop in one region can't
# be overwritten by the other.
artifact=${CHECKS_ARTIFACT:-inventory-checks}

find_run() {
  # Query by artifact, including failed runs and prior attempts of this run.
  # Searching each workflow run individually is expensive on first deployment.
  gh api "repos/$GITHUB_REPOSITORY/actions/artifacts?name=$1&per_page=100" |
    jq -er --arg repo "$GITHUB_REPOSITORY_ID" --arg name "$1" '
      if .artifacts == [] and .total_count == 0 then "initial"
      else
        .artifacts | map(select(.name == $name and
          .workflow_run.head_branch == "main" and
          (.workflow_run.repository_id | tostring) == $repo and
          (.workflow_run.head_repository_id | tostring) == $repo))
        | max_by(.created_at, .id) | select(.expired == false) | .workflow_run.id
      end'
}

restore_cache() {
  mkdir refresh-cache
  local run source=$artifact workflow=inventory-refresh.yml
  run=$(find_run "$source")
  if [[ $artifact == virginia-checks ]]; then
    workflow=refresh-virginia.yml
    if [[ $run == initial ]]; then
      # The first Virginia run takes over whatever the shared copy recorded.
      [[ $GITHUB_RUN_NUMBER == 1 ]] || {
        echo "::error::Virginia checks missing. Recover saved access restrictions before checking it."
        exit 1
      }
      source=inventory-checks workflow=inventory-refresh.yml
      run=$(find_run "$source")
      [[ $run != initial ]] || { echo "::error::No saved access restrictions to start from."; exit 1; }
    fi
  fi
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
    jq -e --arg path ".github/workflows/$workflow" '.path == $path and
      .head_branch == "main" and (.event == "schedule" or .event == "workflow_dispatch")' >/dev/null
  gh run download "$run" --repo "$GITHUB_REPOSITORY" --name "$source" --dir refresh-cache
  [[ -s refresh-cache/inventory-checks.state ]]
  cp refresh-cache/inventory-checks.state .
  echo "Restored inventory checks from run $run."
}

save_cache() {
  # A Durham-only run may be carrying older published Wake rows than the cache.
  if [[ $artifact == inventory-checks && $1 == success && ${DURHAM_ONLY:-false} != true && ${CACHED_ONLY:-false} != true ]]; then
    cp inventory-nc.json nc-catalog.json refresh-cache/
  fi
  cp inventory-checks.state refresh-cache/
}

case "$1" in
  restore) restore_cache ;;
  save) save_cache "${2:-}" ;;
  *) exit 2 ;;
esac
