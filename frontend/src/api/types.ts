export type JobStatus =
  | 'queued'
  | 'in_progress'
  | 'completed'
  | 'waiting'
  | 'requested'
  | 'cancelled'

export interface WorkflowRun {
  id: number
  name: string
  status: JobStatus
  html_url: string
  display_title: string
  conclusion: string
  created_at: string
  run_started_at: string
  updated_at: string
  repository_name: string
}

export interface WorkflowJob {
  id: number
  name: string
  status: JobStatus
  labels: string[]
  html_url: string
  conclusion: string
  created_at: string
  started_at: string
  completed_at: string
  run_id: number
}

export interface Pagination {
  current_page: number
  total_pages: number
  total_count: number
  page_size: number
  has_next: boolean
  has_previous: boolean
}

export interface WorkflowRunsResponse {
  workflow_runs: WorkflowRun[]
  pagination: Pagination
}

export interface WorkflowJobsResponse {
  workflow_jobs: WorkflowJob[]
}

export interface MetricsUpdateEvent {
  running_jobs: number
  queued_jobs: number
  timestamp: string
}

export interface WorkflowUpdateEvent {
  type: 'run' | 'job'
  action: string
  id: number
  status: string
  timestamp: string
  workflow_job?: WorkflowJob
  workflow_run?: WorkflowRun
}

export interface TimeSeriesEntry {
  metric: Record<string, string>
  values: [number, string][]
}

export interface TimeSeriesData {
  status: string
  data: {
    resultType: string
    result: TimeSeriesEntry[]
  }
}

export interface MetricsResponse {
  current_metrics: Record<string, number>
  time_series: {
    running_jobs: TimeSeriesData
    queued_jobs: TimeSeriesData
  }
}

export type Period = 'hour' | 'day' | 'week' | 'month'

export interface FailingJob {
  name: string
  html_url: string
  failures: number
  total: number
  failure_rate: number
}

export interface FailureAnalyticsSummary {
  total_completed: number
  total_failed: number
  total_cancelled: number
  failure_rate: number
  top_failing_jobs: FailingJob[]
}

export interface FailureTrendPoint {
  timestamp: number
  failures: number
  successes: number
  cancelled: number
}

export interface FailureAnalyticsResponse {
  summary: FailureAnalyticsSummary
  trend: FailureTrendPoint[]
}

export interface LabelDemandSummary {
  label: string
  total_jobs: number
  running: number
  queued: number
  avg_queue_seconds: number
}

export interface LabelDemandTrendPoint {
  timestamp: number
  label: string
  count: number
}

export interface LabelDemandResponse {
  summary: LabelDemandSummary[]
  trend: LabelDemandTrendPoint[]
}

export interface RepositoriesResponse {
  repositories: string[]
}

export interface CheckRunOption {
  id: number
  label: string
}

export interface CheckRunOptions {
  repositories: CheckRunOption[]
  providers: CheckRunOption[]
  truncated: boolean
}

export interface CheckRunQuery {
  repositoryId: string
  appId: string
  status: string
  beforeId: string
  includeNative: boolean
}

export interface CheckRunState {
  first_observation_id: number
  last_received_at: string
  ordering_uncertain: boolean
  observation: {
    event: {
      repository: { id: number; full_name: string }
      check_run: {
        id: number
        name: string
        head_sha: string
        status: string
        conclusion: string
        details_url: string
        html_url: string
        started_at: string | null
        completed_at: string | null
        app: { id: number; name: string; slug: string; owner?: { login: string } | null } | null
        pull_requests: { number: number; base: { repo: { id: number; full_name: string } } }[] | null
      }
    }
  }
}

export interface CheckRunStatesResponse {
  checks: CheckRunState[]
  next_before_id: number
}

export interface CommitStatusQuery {
  repositoryId: string
  context: string
  state: string
  beforeId: string
}

export interface CommitStatusState {
  first_observation_id: number
  last_received_at: string
  event: {
    id: number
    repository: { id: number; full_name: string }
    sha: string
    context: string
    state: string
    description: string
    target_url: string
    created_at: string
    updated_at: string | null
    sender: { id: number; login: string } | null
  }
}

export interface CommitStatusStatesResponse {
  statuses: CommitStatusState[]
  next_before_id: number
}
