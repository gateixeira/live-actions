import { useCallback, useState } from 'react'
import { useQueuedRefresh } from '../hooks/useQueuedRefresh'
import { getCheckRunOptions, getCheckRunStates, getCommitStatusStates } from '../api/client'
import type { CheckRunOption, CheckRunOptions, CheckRunState, CheckRunStatesResponse, CommitStatusStatesResponse } from '../api/types'

// Match the API's Unicode code-point limit (HTML maxLength counts UTF-16).
const contextCharacterLimit = 512

const emptyOptions: CheckRunOptions = { repositories: [], providers: [], truncated: false }
const filterClass = 'rounded-lg border border-gray-700 bg-gray-800 px-3 py-2 text-sm text-gray-200'
const buttonClass = 'rounded-lg border border-gray-700 px-3 py-2 text-sm text-gray-200 disabled:opacity-40'

function safeCheckURL(value: string | null): string | undefined {
  if (!value) return undefined
  try {
    const url = new URL(value)
    if ((url.protocol === 'https:' || url.protocol === 'http:') && !url.username && !url.password) return url.href
  } catch { /* Invalid or relative links are not rendered. */ }
}

function CheckRow({ state }: { state: CheckRunState }) {
  const { repository, check_run: run } = state.observation.event
  const link = safeCheckURL(run.details_url) ?? safeCheckURL(run.html_url)
  const provider = run.app?.name || run.app?.slug || (run.app?.id ? 'App #' + run.app.id : 'Unidentified provider')
  const nativeStatus = run.status.replace(/_/g, ' ')
  const nativeConclusion = run.conclusion.replace(/_/g, ' ')
  return (
    <tr className="border-t border-gray-800 align-top">
      <td className="px-3 py-3">
        {link ? <a href={link} target="_blank" rel="noopener noreferrer" className="text-indigo-400 hover:underline">{run.name}</a> : <span>{run.name}</span>}
        <div className="mt-1 text-xs text-gray-500">{repository.full_name} · {run.head_sha.slice(0, 8)}</div>
        {run.pull_requests?.map((pr) => (
          <span key={pr.base.repo.id + ':' + pr.number} className="mr-2 text-xs text-gray-400">{pr.base.repo.full_name} #{pr.number}</span>
        ))}
      </td>
      <td className="px-3 py-3">{provider}</td>
      <td className="px-3 py-3">
        <div>{nativeStatus}</div>
        {nativeConclusion && <div className="text-xs text-gray-400">{nativeConclusion}</div>}
        {state.ordering_uncertain && <div className="text-xs text-amber-400">Ordering uncertain</div>}
      </td>
      <td className="px-3 py-3 text-xs text-gray-400">
        {run.started_at ? new Date(run.started_at).toLocaleString() : 'Unknown'}
      </td>
      <td className="px-3 py-3 text-xs text-gray-400">
        {run.completed_at ? new Date(run.completed_at).toLocaleString() : '—'}
      </td>
      <td className="px-3 py-3 text-xs text-gray-400">{new Date(state.last_received_at).toLocaleString()}</td>
    </tr>
  )
}

function FilterSelect({ label, value, options, onChange }: {
  label: string
  value: string
  options: CheckRunOption[]
  onChange: (value: string) => void
}) {
  return (
    <label className="flex flex-col gap-1 text-xs text-gray-400">
      {label}
      <select value={value} onChange={(e) => onChange(e.target.value)} className={filterClass}>
        <option value="0">All</option>
        {value !== '0' && !options.some((option) => String(option.id) === value) && <option value={value}>ID {value}</option>}
        {options.map((option) => <option key={option.id} value={String(option.id)}>{option.label} ({option.id})</option>)}
      </select>
    </label>
  )
}

interface LiveCheckProps {
  ready: boolean
  refreshSignal: number
  connected: boolean
}

function CheckRuns({ ready, refreshSignal, connected }: LiveCheckProps) {
  const [repositoryId, setRepositoryId] = useState('0')
  const [appId, setAppId] = useState('0')
  const [status, setStatus] = useState('')
  const [includeNative, setIncludeNative] = useState(false)
  const [statusInput, setStatusInput] = useState('')
  const [cursors, setCursors] = useState(['0'])
  const [retry, setRetry] = useState(0)
  const [options, setOptions] = useState(emptyOptions)
  const [optionsUnavailable, setOptionsUnavailable] = useState(false)
  const [result, setResult] = useState<{ key: string; data?: CheckRunStatesResponse; error?: string } | null>(null)
  const beforeId = cursors[cursors.length - 1]
  const key = JSON.stringify([repositoryId, appId, status, beforeId, includeNative])
  const current = result?.key === key ? result : null

  const load = useCallback(async (signal: AbortSignal) => {
    // Publish each outcome independently, but wait for the whole batch
    // before allowing a queued refresh to start.
    await Promise.allSettled([
      getCheckRunOptions(signal).then(
        (choices) => {
          if (signal.aborted) return
          setOptions(choices)
          setOptionsUnavailable(false)
        },
        () => {
          if (!signal.aborted) setOptionsUnavailable(true)
        },
      ),
      getCheckRunStates({ repositoryId, appId, status, beforeId, includeNative }, signal).then(
        (data) => {
          if (!signal.aborted) setResult({ key, data })
        },
        () => {
          if (!signal.aborted) setResult({ key, error: 'Could not load check observations.' })
        },
      ),
    ])
  }, [repositoryId, appId, status, beforeId, includeNative, key])

  useQueuedRefresh(ready, load, refreshSignal, connected, retry)

  return (
    <section className="space-y-4">
      <p className="text-sm text-gray-400">
        Observed GitHub checks from any provider. Recognized native Actions checks are excluded by default on github.com; unclassified checks remain visible. These observations do not contribute to runner metrics.
        Status reflects webhook evidence, not a verified live provider state.
      </p>
      <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => {
        e.preventDefault()
        setStatus(statusInput.trim())
        setCursors(['0'])
      }}>
        <FilterSelect label="Repository" value={repositoryId} options={options.repositories} onChange={(value) => {
          setRepositoryId(value)
          setCursors(['0'])
        }} />
        <FilterSelect label="Provider" value={appId} options={options.providers} onChange={(value) => {
          setAppId(value)
          setCursors(['0'])
        }} />
        <label className="flex flex-col gap-1 text-xs text-gray-400">
          Native status
          <input value={statusInput} onChange={(e) => setStatusInput(e.target.value)} maxLength={128} placeholder="All statuses" className={filterClass} />
        </label>
        <button type="submit" className={buttonClass}>Apply status</button>
        <label className="flex items-center gap-2 text-sm text-gray-400">
          <input type="checkbox" checked={includeNative} onChange={(e) => {
            setIncludeNative(e.target.checked); setCursors(['0'])
          }} /> Include native Actions
        </label>
        <button type="button" className={buttonClass} onClick={() => {
          setRepositoryId('0'); setAppId('0'); setStatus(''); setStatusInput(''); setIncludeNative(false); setCursors(['0'])
        }}>Clear filters</button>
      </form>
      {optionsUnavailable && <p role="status" className="text-xs text-amber-400">Filter choices could not be refreshed. Previously loaded choices remain available.</p>}
      {options.truncated && <p role="status" className="text-xs text-amber-400">Filter choices are limited to 500 per category.</p>}
      {!current && <p role="status" className="text-sm text-gray-400">Loading checks…</p>}
      {current?.error && (
        <div role="alert" className="text-sm text-gray-300">
          {current.error} <button className={buttonClass} onClick={() => setRetry((value) => value + 1)}>Retry</button>
        </div>
      )}
      {current?.data && (
        <>
          {current.data.checks.length === 0 ? (
            <p className="rounded-lg border border-gray-800 p-4 text-sm text-gray-400">No matching check observations. Enable check_run deliveries to start collecting checks.</p>
          ) : (
            <div className="overflow-x-auto rounded-lg border border-gray-800">
              <table className="w-full text-left text-sm text-gray-200">
                <thead className="bg-gray-900 text-xs text-gray-400">
                  <tr>{['Check / Repository', 'Provider', 'Observed state', 'Started', 'Completed', 'Last received'].map((label) => <th key={label} scope="col" className="px-3 py-3">{label}</th>)}</tr>
                </thead>
                <tbody>{current.data.checks.map((state) => <CheckRow key={state.first_observation_id} state={state} />)}</tbody>
              </table>
            </div>
          )}
          <div className="flex items-center justify-end gap-3 text-sm text-gray-400">
            <button type="button" className={buttonClass} disabled={cursors.length === 1} onClick={() => setCursors((previous) => previous.slice(0, -1))}>Previous</button>
            <span>Page {cursors.length}</span>
            <button type="button" className={buttonClass} disabled={!current.data.next_before_id} onClick={() => {
              const next = current.data?.next_before_id
              if (next) setCursors((previous) => [...previous, String(next)])
            }}>Next</button>
          </div>
        </>
      )}
    </section>
  )
}

function CommitStatuses({ ready, refreshSignal, connected }: LiveCheckProps) {
  const [repositoryId, setRepositoryId] = useState('0')
  const [contextInput, setContextInput] = useState('')
  const [contextName, setContextName] = useState('')
  const [stateInput, setStateInput] = useState('')
  const [stateFilter, setStateFilter] = useState('')
  const [cursors, setCursors] = useState(['0'])
  const [retry, setRetry] = useState(0)
  const [options, setOptions] = useState(emptyOptions)
  const [optionsUnavailable, setOptionsUnavailable] = useState(false)
  const [result, setResult] = useState<{ key: string; data?: CommitStatusStatesResponse; error?: string } | null>(null)
  const beforeId = cursors[cursors.length - 1]
  const key = JSON.stringify([repositoryId, contextName, stateFilter, beforeId])
  const current = result?.key === key ? result : null

  const load = useCallback(async (signal: AbortSignal) => {
    // Publish each outcome independently, but wait for the whole batch
    // before allowing a queued refresh to start.
    await Promise.allSettled([
      getCheckRunOptions(signal).then(
        (choices) => {
          if (signal.aborted) return
          setOptions(choices)
          setOptionsUnavailable(false)
        },
        () => {
          if (!signal.aborted) setOptionsUnavailable(true)
        },
      ),
      getCommitStatusStates({ repositoryId, context: contextName, state: stateFilter, beforeId }, signal).then(
        (data) => {
          if (!signal.aborted) setResult({ key, data })
        },
        () => {
          if (!signal.aborted) setResult({ key, error: 'Could not load commit statuses.' })
        },
      ),
    ])
  }, [repositoryId, contextName, stateFilter, beforeId, key])

  useQueuedRefresh(ready, load, refreshSignal, connected, retry)

  return (
    <section className="space-y-4">
      <p className="text-sm text-gray-400">
        Latest observed publication per repository, commit and context. The context and sender are not verified provider identities.
      </p>
      <form className="flex flex-wrap items-end gap-3" onSubmit={(e) => {
        e.preventDefault()
        setContextName(contextInput.trim() ? contextInput : ''); setStateFilter(stateInput.trim()); setCursors(['0'])
      }}>
        <FilterSelect label="Repository" value={repositoryId} options={options.repositories} onChange={(value) => {
          setRepositoryId(value); setCursors(['0'])
        }} />
        <label className="flex flex-col gap-1 text-xs text-gray-400">
          Context
          <input value={contextInput} onChange={(e) => setContextInput(Array.from(e.target.value).slice(0, contextCharacterLimit).join(''))} maxLength={contextCharacterLimit * 2} placeholder="All contexts (exact match)" className={filterClass} />
        </label>
        <label className="flex flex-col gap-1 text-xs text-gray-400">
          Native state
          <input value={stateInput} onChange={(e) => setStateInput(e.target.value)} maxLength={128} placeholder="All states" className={filterClass} />
        </label>
        <button type="submit" className={buttonClass}>Apply filters</button>
        <button type="button" className={buttonClass} onClick={() => {
          setRepositoryId('0'); setContextInput(''); setContextName(''); setStateInput(''); setStateFilter(''); setCursors(['0'])
        }}>Clear filters</button>
      </form>
      {optionsUnavailable && <p role="status" className="text-xs text-amber-400">Filter choices could not be refreshed. Previously loaded choices remain available.</p>}
      {options.truncated && <p role="status" className="text-xs text-amber-400">Filter choices are limited to 500 per category.</p>}
      {!current && <p role="status" className="text-sm text-gray-400">Loading commit statuses…</p>}
      {current?.error && <div role="alert" className="text-sm text-gray-300">
        {current.error} <button type="button" className={buttonClass} onClick={() => setRetry((value) => value + 1)}>Retry</button>
      </div>}
      {current?.data && (
        <>
          {current.data.statuses.length === 0 ? (
            <p className="rounded-lg border border-gray-800 p-4 text-sm text-gray-400">No matching commit statuses. Enable status deliveries to start collecting them.</p>
          ) : (
            <div className="overflow-x-auto rounded-lg border border-gray-800">
              <table className="w-full text-left text-sm text-gray-200">
                <thead className="bg-gray-900 text-xs text-gray-400">
                  <tr>{['Context / Repository', 'Sender', 'State', 'Published', 'Last received'].map((label) => <th key={label} scope="col" className="px-3 py-3">{label}</th>)}</tr>
                </thead>
                <tbody>{current.data.statuses.map(({ first_observation_id, last_received_at, event }) => {
                  const link = safeCheckURL(event.target_url)
                  return (
                    <tr key={first_observation_id} className="border-t border-gray-800 align-top">
                      <td className="px-3 py-3">
                        {link ? <a href={link} target="_blank" rel="noopener noreferrer" className="text-indigo-400 hover:underline">{event.context}</a> : <span>{event.context}</span>}
                        <div className="mt-1 text-xs text-gray-500">{event.repository.full_name} · {event.sha.slice(0, 8)}</div>
                        {event.description && <div className="mt-1 text-xs text-gray-400">{event.description}</div>}
                      </td>
                      <td className="px-3 py-3">{event.sender?.login || 'Unknown'}</td>
                      <td className="px-3 py-3">{event.state}</td>
                      <td className="px-3 py-3 text-xs text-gray-400">{new Date(event.created_at).toLocaleString()}</td>
                      <td className="px-3 py-3 text-xs text-gray-400">{new Date(last_received_at).toLocaleString()}</td>
                    </tr>
                  )
                })}</tbody>
              </table>
            </div>
          )}
          <div className="flex items-center justify-end gap-3 text-sm text-gray-400">
            <button type="button" className={buttonClass} disabled={cursors.length === 1} onClick={() => setCursors((previous) => previous.slice(0, -1))}>Previous</button>
            <span>Page {cursors.length}</span>
            <button type="button" className={buttonClass} disabled={!current.data.next_before_id} onClick={() => {
              const next = current.data?.next_before_id
              if (next) setCursors((previous) => [...previous, String(next)])
            }}>Next</button>
          </div>
        </>
      )}
    </section>
  )
}

export function ExternalChecks(props: LiveCheckProps) {
  const [source, setSource] = useState<'checks' | 'statuses'>('checks')
  return (
    <div className="space-y-4">
      <div role="group" aria-label="Check source" className="flex flex-wrap gap-2">
        <button type="button" aria-pressed={source === 'checks'} className={buttonClass + (source === 'checks' ? ' bg-indigo-500/20' : '')} onClick={() => setSource('checks')}>Check runs</button>
        <button type="button" aria-pressed={source === 'statuses'} className={buttonClass + (source === 'statuses' ? ' bg-indigo-500/20' : '')} onClick={() => setSource('statuses')}>Commit statuses</button>
      </div>
      {source === 'checks' ? <CheckRuns {...props} /> : <CommitStatuses {...props} />}
    </div>
  )
}
