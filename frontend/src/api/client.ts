import type {
  WorkflowRunsResponse,
  WorkflowJobsResponse,
  MetricsResponse,
  FailureAnalyticsResponse,
  LabelDemandResponse,
  RepositoriesResponse,
  Period,
  CheckRunOptions,
  CheckRunStatesResponse,
  CheckRunQuery,
  CommitStatusQuery,
  CommitStatusStatesResponse,
} from './types'

// End-to-end budget for a JSON request, including CSRF recovery and body
// consumption. The shared CSRF flight also has its own independent budget.
const requestTimeoutMs = 15_000

let csrfToken: string | null = null

interface CsrfRefresh {
  controller: AbortController
  promise: Promise<void>
  waiters: number
}

let activeRefresh: CsrfRefresh | null = null

function abortError(): DOMException {
  return new DOMException('Request aborted', 'AbortError')
}

// Race cancellation against the entire operation, even if a transport or
// body reader fails to settle after abort. Late results are never published.
async function withRequestDeadline<T>(
  parent: AbortSignal | undefined,
  run: (signal: AbortSignal) => Promise<T>,
): Promise<T> {
  if (parent?.aborted) throw abortError()
  const controller = new AbortController()
  const signal = controller.signal
  const cancel = () => controller.abort(abortError())
  parent?.addEventListener('abort', cancel, { once: true })
  const timer = setTimeout(() => {
    controller.abort(new DOMException('Request deadline exceeded', 'TimeoutError'))
  }, requestTimeoutMs)
  let onAbort: (() => void) | undefined
  try {
    return await new Promise<T>((resolve, reject) => {
      onAbort = () => reject(signal.reason)
      signal.addEventListener('abort', onAbort, { once: true })
      if (parent?.aborted) {
        cancel()
        return
      }
      run(signal).then(resolve, reject)
    })
  } finally {
    clearTimeout(timer)
    if (onAbort) signal.removeEventListener('abort', onAbort)
    parent?.removeEventListener('abort', cancel)
  }
}

function getCsrfToken(): string | null {
  return csrfToken
}

// Fetch /api/csrf to get the CSRF token and set the cookie
export async function initCsrf(): Promise<void> {
  if (getCsrfToken()) return
  await refreshCsrf()
}

async function fetchCsrfToken(signal: AbortSignal): Promise<void> {
  try {
    const res = await fetch('/api/csrf', { credentials: 'same-origin', signal })
    if (!res.ok || signal.aborted) return
    const data = await res.json()
    if (!signal.aborted && typeof data?.token === 'string' && data.token) csrfToken = data.token
  } catch {
    // Non-fatal: API calls will fail with 403 if CSRF is missing
  }
}

// Callers wait independently. Only the last departing waiter may cancel
// the shared fetch, so a filter change cannot cancel another caller's retry.
async function waitForRefresh(refresh: CsrfRefresh, signal?: AbortSignal): Promise<void> {
  refresh.waiters++
  let onAbort: (() => void) | undefined
  try {
    if (!signal) {
      await refresh.promise
    } else {
      await new Promise<void>((resolve, reject) => {
        onAbort = () => reject(abortError())
        signal.addEventListener('abort', onAbort, { once: true })
        refresh.promise.then(resolve, reject)
        if (signal.aborted) onAbort()
      })
    }
  } finally {
    if (onAbort) signal?.removeEventListener('abort', onAbort)
    refresh.waiters--
    if (activeRefresh === refresh && refresh.waiters === 0) refresh.controller.abort()
  }
}

// Coalesce concurrent refreshes, including init. A delayed 403 for a token
// already replaced by another request does not need another cookie rotation.
async function refreshCsrf(signal?: AbortSignal, rejectedToken?: string | null): Promise<void> {
  if (signal?.aborted) throw abortError()
  // Let a cancelled fetch settle before starting another cookie rotation.
  while (activeRefresh?.controller.signal.aborted) {
    await waitForRefresh(activeRefresh, signal)
  }
  if (signal?.aborted) throw abortError()
  if (!activeRefresh) {
    if (rejectedToken !== undefined && rejectedToken !== csrfToken) return
    const controller = new AbortController()
    const refresh: CsrfRefresh = {
      controller,
      waiters: 0,
      promise: withRequestDeadline(controller.signal, fetchCsrfToken).catch(() => {
        // Failed or cancelled refreshes must not prevent a later flight.
      }).finally(() => {
        if (activeRefresh === refresh) activeRefresh = null
      }),
    }
    activeRefresh = refresh
  }
  await waitForRefresh(activeRefresh, signal)
}

function headers(): Record<string, string> {
  const csrf = getCsrfToken()
  const h: Record<string, string> = { 'Content-Type': 'application/json' }
  if (csrf) h['X-CSRF-Token'] = csrf
  return h
}

async function fetchJson<T>(url: string, signal?: AbortSignal): Promise<T> {
  return withRequestDeadline(signal, (requestSignal) => fetchJsonWithinDeadline<T>(url, requestSignal))
}

async function fetchJsonWithinDeadline<T>(url: string, signal: AbortSignal): Promise<T> {
  const requestToken = getCsrfToken()
  const res = await fetch(url, {
    headers: headers(),
    credentials: 'same-origin',
    signal,
  })
  if (signal.aborted) throw signal.reason
  if (res.status === 403) {
    // CSRF token may be stale after server restart — refresh and retry once
    await refreshCsrf(signal, requestToken)
    if (signal.aborted) throw signal.reason
    const retry = await fetch(url, {
      headers: headers(),
      credentials: 'same-origin',
      signal,
    })
    if (signal.aborted) throw signal.reason
    if (!retry.ok) throw new Error(`${retry.status} ${retry.statusText}`)
    return retry.json()
  }
  if (!res.ok) throw new Error(`${res.status} ${res.statusText}`)
  return res.json()
}

function repoParam(repo: string): string {
  return repo ? `&repo=${encodeURIComponent(repo)}` : ''
}

export async function getWorkflowRuns(
  page = 1,
  limit = 25,
  repo = '',
  status = '',
): Promise<WorkflowRunsResponse> {
  const statusParam = status ? `&status=${encodeURIComponent(status)}` : ''
  return fetchJson(`/api/workflow-runs?page=${page}&limit=${limit}${repoParam(repo)}${statusParam}`)
}

export async function getWorkflowJobs(
  runId: number,
): Promise<WorkflowJobsResponse> {
  return fetchJson(`/api/workflow-jobs/${runId}`)
}

export async function getMetrics(period: Period): Promise<MetricsResponse> {
  return fetchJson(`/api/metrics/query_range?period=${period}`)
}

export async function getFailureAnalytics(
  period: Period,
  repo = '',
): Promise<FailureAnalyticsResponse> {
  return fetchJson(`/api/analytics/failures?period=${period}${repoParam(repo)}`)
}

export async function getLabelDemand(
  period: Period,
  repo = '',
): Promise<LabelDemandResponse> {
  return fetchJson(`/api/analytics/labels?period=${period}${repoParam(repo)}`)
}

export async function getRepositories(): Promise<RepositoriesResponse> {
  return fetchJson('/api/repositories')
}

export function getCheckRunOptions(signal?: AbortSignal): Promise<CheckRunOptions> {
  return fetchJson('/api/external-checks/options', signal)
}

export function getCheckRunStates(query: CheckRunQuery, signal?: AbortSignal): Promise<CheckRunStatesResponse> {
  const params = new URLSearchParams({
    repository_id: query.repositoryId,
    app_id: query.appId,
    status: query.status,
    before_id: query.beforeId,
    include_native: String(query.includeNative),
    limit: '25',
  })
  return fetchJson('/api/external-checks?' + params.toString(), signal)
}

export function getCommitStatusStates(query: CommitStatusQuery, signal?: AbortSignal): Promise<CommitStatusStatesResponse> {
  const params = new URLSearchParams({
    repository_id: query.repositoryId,
    context: query.context,
    state: query.state,
    before_id: query.beforeId,
    limit: '25',
  })
  return fetchJson('/api/commit-statuses?' + params.toString(), signal)
}
