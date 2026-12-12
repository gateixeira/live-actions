#!/usr/bin/env bash
set -euo pipefail

if (( $# < 2 || $# > 4 )); then
  echo "Usage: $0 OWNER/REPO PR_NUMBER [HOOK_ID [DELIVERY_ID]]" >&2
  exit 2
fi

repo=$1
pr=$2
hook=${3:-}
delivery=${4:-}
if [[ ! "$repo" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ||
      ! "$pr" =~ ^[1-9][0-9]*$ ||
      ( -n "$hook" && ! "$hook" =~ ^[1-9][0-9]*$ ) ||
      ( -n "$delivery" && ! "$delivery" =~ ^[1-9][0-9]*$ ) ||
      ( -n "$delivery" && -z "$hook" ) ]]; then
  echo "Invalid repository, PR or delivery identifiers" >&2
  exit 2
fi

command -v gh >/dev/null
command -v jq >/dev/null

head=$(gh api "repos/$repo/pulls/$pr" --jq '.head.sha')
if [[ ! "$head" =~ ^[a-fA-F0-9]{40}$ ]]; then
  echo "Invalid head SHA" >&2
  exit 1
fi

printf '=== SNAPSHOT %s ===\n' "$(date -u +%FT%TZ)"
printf 'REPOSITORY=%s\nPR=%s\nHEAD=%s\n' "$repo" "$pr" "$head"
echo "=== CHECK RUNS (filter=all within API coverage) ==="
echo "CHECK_RUN_COVERAGE=LATEST_1000_CHECK_SUITES_MAX"
echo "Check runs outside the latest 1000 suites may be omitted; pagination does not remove this API limit."
gh api --paginate "repos/$repo/commits/$head/check-runs?filter=all&per_page=100" |
  jq -s '[.[].check_runs[] | {id,name,status,conclusion,head_sha,
    app:{id:.app.id,slug:.app.slug},started_at,completed_at,
    pull_requests:[.pull_requests[]?.number]}]'

echo "=== LEGACY COMMIT STATUSES ==="
gh api --paginate "repos/$repo/commits/$head/statuses?per_page=100" |
  jq -s '[.[][] | {id,context,state,creator:.creator.login,created_at,updated_at}]'

if [[ -n "$hook" ]]; then
  echo "=== REPOSITORY HOOK DELIVERIES ==="
  gh api --paginate "repos/$repo/hooks/$hook/deliveries?per_page=100" |
    jq -s '[.[][] | select(.event=="check_run" or .event=="status") |
      {id,event,action,delivered_at,status_code,redelivery}]'
fi

if [[ -n "$delivery" ]]; then
  echo "=== SELECTED DELIVERY ==="
  gh api "repos/$repo/hooks/$hook/deliveries/$delivery" |
    jq '{id,event,action,delivered_at,status_code,
      payload:(.request.payload | if type=="string" then fromjson else . end |
        {action,repository:{id:.repository.id,full_name:.repository.full_name},
        check_run:(.check_run | if .==null then null else
          {id,name,head_sha,status,conclusion,app:{id:.app.id,slug:.app.slug},
           started_at,completed_at,pull_requests:[.pull_requests[]?.number]} end),
        id,sha,context,state,created_at,updated_at})}'
fi

current=$(gh api "repos/$repo/pulls/$pr" --jq '.head.sha')
if [[ "$current" != "$head" ]]; then
  echo "PR head changed during snapshot; repeat with the current head" >&2
  exit 1
fi
echo "=== SNAPSHOT FINISHED (API coverage limits apply) ==="
