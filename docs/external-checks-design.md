# External checks: implementation contract

Related: [upstream #29](https://github.com/gateixeira/live-actions/issues/29), [#28](https://github.com/gateixeira/live-actions/issues/28).

## Evidence and limits

On 2026-12-11, the GitHub Checks REST API returned a CodeRabbit check
(`app.slug=coderabbitai`, `status=completed`, `conclusion=skipped`)
on [bruno-vscode #126](https://github.com/usebruno/bruno-vscode/pull/126).
Its `pull_requests` array was empty. Checks on MarkFlow #666 also
included native Actions checks (`app.slug=github-actions`). These
are REST observations, not a captured webhook sequence, and do not
establish whether a manual full review creates a new check ID.

GitHub repository and organization check_run webhooks emit created
and completed actions, not every intermediate transition. See
[GitHub's webhook contract](https://docs.github.com/en/webhooks/webhook-events-and-payloads#check_run).
A dashboard must distinguish observed nonterminal status from a
confirmed running state. An empty PR association is valid.

## Additional REST observations (2026-12-11)

The fork's Live Actions PR #1 returned separate CodeRabbit check IDs for
a skipped automatic check and a subsequent successful manual full review
on each unchanged commit SHA:

| Head SHA | Skipped check ID | Successful full review check ID |
| --- | ---: | ---: |
| f860ca5 | 149983771043 | 149987606966 |
| 2f59646 | 150000584030 | 150028432085 |
| a7d7d70 | 150039179040 | 150077457699 |

The observed app identity was ID 347564, slug and owner coderabbitai.
MarkFlow #666 also returned native GitHub Actions metadata (app ID
15368, slug github-actions, owner github), including jobs whose names
refer to a quality provider. Check names alone do not classify origin.
The observed app IDs are examples from github.com, not portable
enterprise-host constants.

These observations support keying checks by repository and check ID
rather than by name or commit SHA. They do not establish how every
provider handles reruns or which intermediate webhook states arrive.
No legacy statuses were returned for these sampled heads. Repository
hook delivery inspection was unavailable through the connected API,
so actual delivery capture and same-ID lifecycle ordering remain open.

The typed webhook decoder in models/check_run.go is registered with
the ingest pipeline. Synthetic contract tests cover nullable metadata,
native values, identity validation and completion-first payloads.

## Persistence increment

Migration 000003 stores immutable typed observations, indexed by repository
ID, check run ID and local insertion cursor. The delivery ID is unique within
that check identity. A replay of the same delivery is a no-op; different
deliveries remain separate evidence even if their snapshots match. Local
insertion/receipt order is not authoritative lifecycle order.

This deliberately does not implement a lossy last-write-wins projection.
Completion-first delivery retains both completion and creation evidence;
a subsequent same-ID reopen or conflicting timestamp can be evaluated
without having destroyed the earlier observation. Missing timestamps remain
unknown. Only typed fields are persisted, not webhook headers or the raw
payload. The observation reader is bounded and uses keyset pagination.

The store, retention, current-state projection and webhook handler are
implemented. Existing runner metrics and workflow storage remain unchanged.
The migration creates an empty table for existing installations. Actual
provider webhook capture remains pending.

## Observed-state projection and retention

A representative observation is selected per repository/check identity.
Completed observations use the native completion time; nonterminal
observations use the native start time. Dated evidence sorts ahead of
undated evidence. Equal or absent timestamps favor completed observations
and use delivery ID as a deterministic, non-chronological tie-breaker.
The projection returns an explicit ordering-uncertain flag whenever
conflicting status/conclusion evidence has equal or incomparable timestamps.
The flag considers all retained evidence within the identity, including
conflicts between older observations after a newer representative arrives.
An undated queued creation followed by a completion may therefore be
flagged uncertain, even if it was an ordinary lifecycle. A dated later
start can supersede an earlier completion; this is observed evidence,
not proof of a distinct attempt. Do not label the projection a verified
live state or infer a running transition that was never observed.

Existing DATA_RETENTION_DAYS cleanup now expires entire check identities
whose newest receipt precedes the cutoff. It retains older completion
evidence for identities with newer observations, so cleanup alone cannot
regress their displayed state. Deduplication is scoped to retained history.
The unreleased migration uses AUTOINCREMENT for non-reused local cursors.
Detail lookup is scoped to one indexed identity; dashboard pagination and
filtering use the indexed list projection described below. No external API
is called.

## Ingest and single-check API increment

The check_run handler is now registered with the existing transport-neutral
ingest pipeline. Repository and organization webhook subscriptions can
include check_run; WebSocket users may add check_run to GITHUB_EVENTS.
Defaults are unchanged. Unsupported actions are acknowledged as ignored,
invalid created/completed payloads are rejected, and the queue timestamp
remains zero when GitHub supplies no native lifecycle time. A successful
nonduplicate observation emits the coalesced external_checks_update
invalidation, separate from workflow and metric updates.

GET /api/external-checks/:repository_id/:check_run_id returns the observed
state under the existing origin/CSRF middleware. It is not an authoritative
live query. The dashboard list, source classification, frontend
subscription and legacy status events are implemented. No external
provider credentials or network calls are required. The tests
exercise signed HTTP intake and the shared Ingest entry point using a
temporary SQLite database; actual WebSocket relay and provider deliveries
remain unverified.

## Dashboard list API increment

GET /api/external-checks accepts optional repository_id, app_id (0 for
all, -1 for unidentified), status, before_id and limit (1–100). It returns
one representative state per retained check identity and next_before_id
(0 at the end). Filters operate on the representative observation, not
any historical state. Detail and list share projection ordering and
uncertainty predicates. The cursor is the first local observation ID,
not an execution timestamp, and is stable until that identity expires.

The list read path uses indexed identity lookups and keyset pagination.
Sparse filters can still scan retained evidence. Benchmark against
realistic retention volumes before enabling dashboard refresh in production.
All checks are retained separately from workflow and runner metrics,
with no provider-specific adapter.

## Filter discovery

GET /api/external-checks/options returns repository and app filter
identities from retained observations, independent of page contents.
Names are display labels, not keys. Each category is capped at 500
options and truncation is explicit. Discovery includes historical
providers, so a filter may return no representative state.
Native Actions classification is applied to the list, not to discovery.
The check view is separate from runner metrics and must not imply every app
is external. Discovery results are cached per database wrapper for 30
seconds after a successful query. Concurrent callers share a bounded
10-second query and cancel their own waits independently; failures are
not cached. New options and retention removals become visible after cache
expiry and the next discovery request.

## Frontend increment

The External Checks navigation entry uses independent repository/app ID
filters and a native status input. It displays retained observations,
native conclusions, ordering uncertainty and native/receipt timestamps.
Links are rendered only for absolute HTTP(S) URLs without credentials.
The existing SSE connection receives external_checks_update; the view
uses throttled invalidations, reconnect refresh and a 30-second fallback
poll. Requests are cancelled when filter/page context changes. The
check-run view excludes recognized native Actions by default on github.com;
legacy statuses appear in a separate view.

## Native Actions visibility

For the configured github.com host only, the list defaults to excluding
representative observations with a positive App ID, app slug github-actions
and app owner github. This identifies the native GitHub integration using
the supplied App metadata, not a check name or an external-provider allowlist.
include_native=true restores all checks; evidence is never discarded.
Enterprise/unknown hosts and incomplete identity metadata remain visible.
The filter assumes a single configured GitHub host. Options include all
retained identities, including native ones. Runner metrics remain unchanged.

## Legacy commit statuses

The status webhook is decoded independently of check_run using the
[GitHub status payload](https://docs.github.com/en/webhooks/webhook-events-and-payloads#status).
Migration 000004 retains immutable status publications by repository/status
ID. The latest view groups by repository, normalized SHA and case-insensitive
context; it uses native creation time and status ID as a deterministic
tie-breaker. Later pending publications can supersede success. The sender
is an observed actor, not a verified app/provider. Status IDs and check IDs
are not merged or deduplicated across sources. Retention expires whole
streams. GET /api/commit-statuses supports repository_id, context, state,
before_id and limit. Both transports reuse the external_checks_update
invalidation. Repository discovery includes status-only repositories.
Enable status deliveries on the webhook or add status to GITHUB_EVENTS;
existing subscription defaults remain unchanged. No provider API or
provider-specific credentials are needed.

## Commit status frontend

The External Checks page has separate Check runs and Commit statuses
views. The latter exposes the context stream, sender, native state and
publication/receipt timestamps with repository/context/state filters
and keyset pagination. Both use the same SSE invalidation, cancellation,
fallback polling, and safe external-link handling. Only the selected
view is mounted and polls. No cross-source equivalence is inferred.

## Query cost and integration audit

The initial check list ranked all retained observations per request.
The list now walks first observations in descending cursor order, uses
indexed identity lookups for each candidate, and calculates uncertainty
only for the selected page. Detail projection semantics are unchanged.
A local Python SQLite 3.46.1 in-memory synthetic comparison with two
observations per identity, 20 repositories and 26-row pages returned
identical rows for all, repository, provider/status, cursor and empty
filters at 10,000 and 100,000 observations. At 100,000 observations,
median of three executions (milliseconds, old -> new):
all 592.7 -> 0.3; repository 35.5 -> 0.5; provider/status 585.1 -> 2.7;
cursor 549.2 -> 3.6; empty 546.4 -> 264.6. These are not S10 or
modernc driver production benchmarks. Sparse/empty filters, discovery,
and cleanup can still scan retained history. Legacy status lists now use
indexed stream anchors and publication selection (see below).
No materialized state table was introduced.

Replay workers now start after the handler registry is populated.
Actual provider webhook capture and production performance validation remain
required. Repository test results are tracked against the reviewed commit. The README documents opt-in subscriptions and freshness limits.

## Review hardening: retained conflicts and status pagination

Both check-run projections group the selected identity's evidence by native
timestamp. Equal-time differences or differences involving undated evidence
remain visible as uncertainty until the identity expires. Representative
selection is unchanged. This avoids a quadratic pairwise join.

Commit status pagination walks the earliest local ID of each stream, using
an anchor index on repository, SHA, context and ID and the existing native
publication index. The latest publication is selected before the state
filter; receipt aggregation runs only for selected page rows. The added
index belongs to unreleased migration 000004. Existing released databases
upgrade normally; recreate disposable pre-release databases if needed.

Synthetic in-memory SQLite 3.46.1 verification used 10k and 100k shuffled
publications, two per stream, 20 repositories and 26-row pages. At 100k
rows, median of three executions (milliseconds, previous -> indexed):
all 308.27 -> 1.76; repository 21.32 -> 0.83; context/state 57.62 -> 2.03;
cursor 309.40 -> 3.39; empty 325.61 -> 190.43. Both queries returned equal
results for all tested filters/cursors. A separate randomized comparison
of the grouped uncertainty rule against a pairwise oracle passed 2,000
histories. These are synthetic results, not S10 or modernc driver results.
Sparse filters can still require a retained-history scan.

## Review hardening: replay and timestamp precision

Transient failures during persisted replay remain pending; only permanent
handler errors are marked failed. Both spill serializers retain fractional
receipt timestamps. Age eligibility compares normalized SQLite date values
to remain compatible with older timestamp strings; eligibility is not a
native lifecycle ordering key. Observation receipt storage remains millisecond
resolution. The unreleased migration 000003 now stores a nullable fixed-width
UTC nanosecond event_time key, computed at insertion from native timestamps.
Detail/list selection and conflict detection share this exact key. Existing
production schema versions 1–2 upgrade normally; recreate disposable
pre-release databases created with the earlier migration 000003.
Legacy status publication ordering uses the same timestamp format.

## Review hardening: frontend refresh

Both source views use one queued-refresh hook. A filter/page change or
unmount cancels the previous query generation. SSE, reconnect, retry and
fallback poll triggers coalesce while a request batch is active; they
never abort a same-query batch. Both requests settle before a trailing
refresh starts. Nonblank commit status context input is preserved verbatim.

## Review hardening: independent refresh outcomes

CSRF refreshes are single-flight within the client module, including
initialization. Parallel callers share one cookie rotation but wait with
independent cancellation signals. When the last waiter leaves, the shared
fetch is cancelled; a replacement flight waits for it to settle. A delayed
403 for a superseded token retries with the replacement instead of rotating
the cookie again. A cancelled caller cannot initiate a retry, and an aborted
shared fetch cannot update the cached token. This coordination is scoped to
one client instance; it does not coordinate separate browser tabs.
Both source views preserve successful observation
results even if filter discovery fails; last successful filter choices remain
available with an explicit warning until discovery succeeds again.
Each response is published as soon as it settles, without waiting for
its sibling. The refresh scheduler still waits for both requests before
starting a queued batch. Each JSON request has a 15-second end-to-end
deadline, including CSRF recovery and response-body parsing. Timed-out
requests settle so the queued batch or Retry can proceed. The shared CSRF
flight has its own 15-second deadline.

Commit-status context filters accept up to 512 Unicode code points, with
valid UTF-8 required on the server. The frontend counts code points rather
than UTF-16 code units; nonblank context whitespace is preserved. This
bounds filtering without imposing a new ingestion restriction.

## Boundaries

- Use the existing transport-neutral `WebhookHandler.Ingest` and
  `EventHandler` registry for HTTP and WebSocket.
- Reuse the existing ordering queue, but keep check lifecycle rules
  separate from workflow job priorities. Inspect same-ID reopen behavior
  before deciding which lifecycle updates can be rejected.
- Add a dedicated SQLite migration and read/write methods. Identify check
  runs by repository ID and check run ID; retain SHA, native status,
  conclusion, optional app identity and PR associations, URLs and times.
  Use stable app IDs when present and do not key records by display name.
- For legacy commit statuses, preserve distinct status IDs and derive a
  latest view per repository, commit SHA and context using upstream
  timestamps and deterministic tie-breaking.
- Do not assume all statuses are external or all contexts are unique
  providers. Use authoritative metadata for Actions classification;
  keep unclassified sources visible and separate from runner metrics.
- Make stale an observation/freshness flag, not a replacement for
  the upstream status. Optional reconciliation may be added later.
- Reuse current origin validation, API pagination, SSE lifecycle,
  repository discovery, retention and embedded React UI. Validate
  external links before rendering them; do not render provider HTML.
- No provider secrets, name allowlist or vendor-specific API is needed
  for the core. Provider-specific review modes are not guaranteed by
  GitHub and are explicitly not part of the initial contract.

## Integration map

| Area | Existing integration point |
| --- | --- |
| Registration | handlers/event_handler.go |
| Ingest | handlers/webhook_handler.go |
| Ordering | internal/services/event_ordering_service.go |
| Persistence | internal/database/interface.go, migrations, mock.go |
| HTTP routes | cmd/server/server.go, handlers/api.go |
| Repository discovery | internal/database/repo_filter.go |
| Cleanup | internal/services/cleanup_service.go |
| Live updates | handlers/sse_handler.go, frontend/src/hooks/useSSE.ts |
| UI | frontend/src/App.tsx, components/Sidebar.tsx, api/client.ts |

## Implementation sequence

1. Capture real check and status observations using the read-only
   probe below, including before/during/after a manually requested
   review when available. Check webhook delivery actions and IDs.
2. Implement the check-run model, migrations, handler, and storage
   with tests for duplicate/out-of-order events, completion-first,
   unknown app and absent PR associations.
3. Expose a dedicated API and SSE notification, integrate repository
   discovery and retention, add a paginated UI and tests.
4. Extend to legacy statuses. Validate metrics isolation, existing
   installations, both transports and security behavior.
5. Validate on the fork and submit one focused upstream PR.

## Read-only probe

Prerequisites: Bash, GitHub CLI (`gh`), and `jq` on `PATH`, with an
authenticated GitHub CLI session that has repository read access:

```sh
scripts/inspect-external-checks.sh OWNER/REPO PR_NUMBER
# Optionally inspect delivery metadata for an existing repository hook:
scripts/inspect-external-checks.sh OWNER/REPO PR_NUMBER HOOK_ID
# Optionally inspect selected fields from a specific delivery:
scripts/inspect-external-checks.sh OWNER/REPO PR_NUMBER HOOK_ID DELIVERY_ID
```

Hook inspection requires permission to read repository webhook deliveries.
The probe does not modify hooks, request reviews, or print full payloads,
headers, or tokens. Record multiple snapshots and compare IDs and status.
REST snapshots alone are not evidence of which webhook actions were emitted.
The Git-reference check-runs endpoint is limited to the latest 1000 check
suites, even with pagination and filter=all. The probe explicitly reports
this coverage limit; missing runs are not evidence of absence. For an
exhaustive available-run investigation, enumerate suites and paginate
runs per suite instead.
