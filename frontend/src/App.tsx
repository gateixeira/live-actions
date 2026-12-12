import { useState, useEffect, useCallback, useMemo, useRef } from 'react'
import { Search, ChevronDown, Menu } from 'lucide-react'
import { MetricsCards } from './components/MetricsCards'
import { DemandChart } from './components/DemandChart'
import { WorkflowTable } from './components/WorkflowTable'
import { FailureAnalytics } from './components/FailureAnalytics'
import { LabelDemand } from './components/LabelDemand'
import { DashboardRepoScope } from './components/DashboardRepoScope'
import { Sidebar } from './components/Sidebar'
import { ExternalChecks } from './components/ExternalChecks'
import { useSSE } from './hooks/useSSE'
import { useThrottledLive } from './hooks/useThrottledLive'
import { usePausableLive } from './hooks/usePausableLive'
import { getMetrics, getRepositories, initCsrf } from './api/client'
import type { MetricsResponse, Period } from './api/types'

type Page = 'dashboard' | 'failures' | 'labels' | 'external-checks'

const PAGE_TITLES: Record<Page, string> = {
  dashboard: 'Dashboard',
  failures: 'Failure Analytics',
  labels: 'Runner Labels',
  'external-checks': 'External Checks',
}

const STATUS_OPTIONS = [
  { id: '', label: 'All statuses' },
  { id: 'requested', label: 'Requested' },
  { id: 'in_progress', label: 'In Progress' },
  { id: 'queued', label: 'Queued' },
  { id: 'stale', label: 'Stale' },
  { id: 'success', label: 'Success' },
  { id: 'failure', label: 'Failed' },
  { id: 'cancelled', label: 'Cancelled' },
  { id: 'action_required', label: 'Action Required' },
]

export default function App() {
  const [activePage, setActivePage] = useState<Page>('dashboard')
  const [sidebarOpen, setSidebarOpen] = useState(false)
  const [period, setPeriod] = useState<Period>('day')
  const [metricsData, setMetricsData] = useState<MetricsResponse | null>(null)
  const [ready, setReady] = useState(false)
  const [selectedRepo, setSelectedRepo] = useState('')
  const [selectedStatus, setSelectedStatus] = useState('')
  const [repos, setRepos] = useState<string[]>([])
  const [repoLoadState, setRepoLoadState] = useState<'loading' | 'loaded' | 'error'>('loading')
  const [repoLoadAttempt, setRepoLoadAttempt] = useState(0)
  const [repoSearchOpen, setRepoSearchOpen] = useState(false)
  const [repoSearch, setRepoSearch] = useState('')

  // Pause UI updates while the user is interacting with the dashboard
  // content (hovering, focusing inputs, expanding rows, etc.). Updates
  // continue to be captured in the background; they are committed when
  // interaction ends or on the next 30s tick.
  const [interacting, setInteracting] = useState(false)

  // Refresh model:
  //   - SSE is the single source of truth for the live `running`/`queued`
  //     counters; updates land on the cards as soon as they arrive (paused
  //     while the user is interacting with the table to avoid jitter).
  //   - The 30s REST poll only refreshes the chart history and the
  //     aggregate metrics (avg_queue_time / avg_run_time / peak_demand). Its
  //     `current_metrics.running_jobs/queued_jobs` is used solely as the
  //     initial seed before the first SSE event arrives.
  //   - WorkflowTable refetches on workflow_update, but throttled to 30s so
  //     a burst of events does not trigger a refetch storm.
  const [liveRunning, setLiveRunningLatest] = usePausableLive<number | null>(null, {
    paused: interacting,
  })
  const [liveQueued, setLiveQueuedLatest] = usePausableLive<number | null>(null, {
    paused: interacting,
  })
  const [workflowRefresh, bumpWorkflowRefresh] = useThrottledLive<number>(0, {
    paused: interacting,
  })
  const workflowRefreshTickRef = useRef(0)
  const [checkRefresh, bumpCheckRefresh] = useThrottledLive(0)
  const checkRefreshTickRef = useRef(0)

  useEffect(() => {
    initCsrf().then(() => setReady(true))
  }, [])

  useEffect(() => {
    if (!ready) return
    let cancelled = false
    getRepositories()
      .then((r) => {
        if (cancelled) return
        setRepos(r.repositories)
        setRepoLoadState('loaded')
      })
      .catch((err) => {
        if (cancelled) return
        console.error('Failed to load repositories', err)
        setRepoLoadState('error')
      })
    return () => { cancelled = true }
  }, [ready, repoLoadAttempt])

  const loadMetrics = useCallback(
    (p: Period) => {
      getMetrics(p)
        .then(setMetricsData)
        .catch((err) => console.error('Failed to load metrics', err))
    },
    [],
  )

  useEffect(() => {
    if (!ready) return
    loadMetrics(period)
    const interval = setInterval(() => loadMetrics(period), 30_000)
    return () => clearInterval(interval)
  }, [period, loadMetrics, ready])

  const { connected } = useSSE({
    onMetricsUpdate: (data) => {
      setLiveRunningLatest(data.running_jobs)
      setLiveQueuedLatest(data.queued_jobs)
    },
    onExternalChecksUpdate: () => {
      checkRefreshTickRef.current += 1
      bumpCheckRefresh(checkRefreshTickRef.current)
    },
    onWorkflowUpdate: () => {
      workflowRefreshTickRef.current += 1
      bumpWorkflowRefresh(workflowRefreshTickRef.current)
    },
  })

  const running = liveRunning ?? metricsData?.current_metrics?.running_jobs ?? 0
  const queued = liveQueued ?? metricsData?.current_metrics?.queued_jobs ?? 0
  const avgQueueTime = metricsData?.current_metrics?.avg_queue_time ?? 0
  const avgRunTime = metricsData?.current_metrics?.avg_run_time ?? 0
  const peakDemand = metricsData?.current_metrics?.peak_demand ?? 0

  const filteredRepos = useMemo(() => {
    if (!repoSearch) return repos
    const lower = repoSearch.toLowerCase()
    return repos.filter((r) => r.toLowerCase().includes(lower))
  }, [repos, repoSearch])

  return (
    <div className="flex min-h-screen">
      <Sidebar
        activePage={activePage}
        onNavigate={setActivePage}
        connected={connected}
        open={sidebarOpen}
        onClose={() => setSidebarOpen(false)}
      />

      {/* Main content */}
      <main className="min-w-0 flex-1 min-h-screen md:ml-56">
        {/* Page header */}
        <header className="sticky top-0 z-20 flex h-14 items-center justify-between border-b border-gray-800 bg-gray-950/80 px-6 backdrop-blur-sm">
          <div className="flex items-center gap-3">
            <button
              onClick={() => setSidebarOpen(true)}
              className="-ml-1 rounded-lg p-1.5 text-gray-400 hover:bg-gray-800 hover:text-gray-200 md:hidden"
              aria-label="Open navigation menu"
            >
              <Menu className="h-5 w-5" />
            </button>
            <h1 className="text-base font-semibold text-white">{PAGE_TITLES[activePage]}</h1>
          </div>

          {/* Workflow filters; external checks use stable IDs of their own. */}
          {activePage !== 'external-checks' && <div className="flex items-center gap-3">
            {/* Repository filter */}
            <div className="relative">
              <button
                onClick={() => setRepoSearchOpen(!repoSearchOpen)}
                className="flex items-center gap-2 rounded-lg border border-gray-700 bg-gray-800 px-3 py-1.5 text-xs text-gray-300 hover:border-gray-600 transition-colors"
              >
                <Search className="h-3.5 w-3.5 text-gray-500" />
                <span className="max-w-[140px] truncate">{selectedRepo || 'All repositories'}</span>
                <ChevronDown className="h-3 w-3 text-gray-500" />
              </button>

              {repoSearchOpen && (
                <>
                  <div className="fixed inset-0 z-10" onClick={() => { setRepoSearchOpen(false); setRepoSearch('') }} />
                  <div className="absolute right-0 top-full z-20 mt-1 w-64 overflow-hidden rounded-lg border border-gray-700 bg-gray-800 shadow-xl">
                    <div className="border-b border-gray-700 p-2">
                      <input
                        type="text"
                        autoFocus
                        aria-label="Search repositories"
                        placeholder="Search repositories..."
                        value={repoSearch}
                        onChange={(e) => setRepoSearch(e.target.value)}
                        className="w-full rounded-md border border-gray-600 bg-gray-900 px-3 py-1.5 text-xs text-gray-200 placeholder-gray-500 outline-none focus:border-indigo-500"
                      />
                    </div>
                    <div className="max-h-48 overflow-y-auto py-1">
                      <button
                        onClick={() => { setSelectedRepo(''); setRepoSearchOpen(false); setRepoSearch('') }}
                        className="w-full px-3 py-1.5 text-left text-xs text-gray-300 hover:bg-gray-700"
                      >
                        All repositories
                      </button>
                      {filteredRepos.map((r) => (
                        <button
                          key={r}
                          onClick={() => { setSelectedRepo(r); setRepoSearchOpen(false); setRepoSearch('') }}
                          className="w-full px-3 py-1.5 text-left text-xs text-gray-300 hover:bg-gray-700"
                        >
                          {r}
                        </button>
                      ))}
                      {repoLoadState === 'loading' && (
                        <p role="status" className="px-3 py-2 text-xs text-gray-400">
                          Loading repositories…
                        </p>
                      )}
                      {repoLoadState === 'error' && (
                        <div role="alert" className="px-3 py-2 text-xs text-gray-300">
                          <p>Could not load repositories.</p>
                          <button
                            type="button"
                            onClick={() => {
                              setRepoLoadState('loading')
                              setRepoLoadAttempt((attempt) => attempt + 1)
                            }}
                            className="mt-2 rounded px-2 py-1 text-indigo-300 hover:bg-gray-700"
                          >
                            Retry
                          </button>
                        </div>
                      )}
                      {repoLoadState === 'loaded' && repos.length === 0 && (
                        <p role="status" className="px-3 py-2 text-xs text-gray-400">
                          No repositories available.
                        </p>
                      )}
                      {repoLoadState === 'loaded' && repos.length > 0 && filteredRepos.length === 0 && (
                        <div role="status" className="px-3 py-2 text-xs text-gray-400">
                          <p>No repositories match “{repoSearch}”.</p>
                          <button
                            type="button"
                            onClick={() => setRepoSearch('')}
                            className="mt-2 rounded px-2 py-1 text-indigo-300 hover:bg-gray-700"
                          >
                            Clear search
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                </>
              )}
            </div>

            {/* Status filter (dashboard only) */}
            {activePage === 'dashboard' && (
              <select
                value={selectedStatus}
                onChange={(e) => setSelectedStatus(e.target.value)}
                className="rounded-lg border border-gray-700 bg-gray-800 px-3 py-1.5 text-xs text-gray-300 outline-none hover:border-gray-600 focus:border-indigo-500 transition-colors"
              >
                {STATUS_OPTIONS.map((opt) => (
                  <option key={opt.id} value={opt.id}>{opt.label}</option>
                ))}
              </select>
            )}
          </div>}
        </header>

        {/* Page content */}
        <div className="p-4 md:p-6">
          {activePage === 'dashboard' && (
            <div className="space-y-6">
              {selectedRepo && <DashboardRepoScope repo={selectedRepo} />}
              <MetricsCards
                running={running}
                queued={queued}
                avgQueueTime={avgQueueTime}
                avgRunTime={avgRunTime}
                peakDemand={peakDemand}
              />
              <DemandChart
                data={metricsData}
                period={period}
                onPeriodChange={(p) => {
                  setPeriod(p)
                  loadMetrics(p)
                }}
              />
              <div
                onMouseEnter={() => setInteracting(true)}
                onMouseLeave={() => setInteracting(false)}
                onFocusCapture={() => setInteracting(true)}
                onBlurCapture={(e) => {
                  // Only un-pause when focus leaves the table region entirely.
                  if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                    setInteracting(false)
                  }
                }}
              >
                <WorkflowTable
                  key={`${selectedRepo}:${selectedStatus}`}
                  ready={ready}
                  refreshSignal={workflowRefresh}
                  repo={selectedRepo}
                  status={selectedStatus}
                />
              </div>
            </div>
          )}

          {activePage === 'failures' && (
            <FailureAnalytics ready={ready} repo={selectedRepo} />
          )}

          {activePage === 'external-checks' && (
            <ExternalChecks ready={ready} refreshSignal={checkRefresh} connected={connected} />
          )}

          {activePage === 'labels' && (
            <LabelDemand ready={ready} repo={selectedRepo} />
          )}
        </div>
      </main>
    </div>
  )
}
