import { useEffect, useRef } from 'react'

/**
 * Run one request batch at a time for the current query. Refresh triggers
 * arriving while busy coalesce into one trailing batch, rather than aborting
 * the active request. A new query or unmount cancels the old generation.
 * The caller must memoize load and ignore results after signal.aborted.
 */
export function useQueuedRefresh(
  ready: boolean,
  load: (signal: AbortSignal) => Promise<void>,
  refreshSignal: number,
  connected: boolean,
  retry: number,
) {
  const requestRef = useRef<(() => void) | null>(null)
  const previous = useRef({ refreshSignal, connected, retry })

  useEffect(() => {
    if (!ready) return
    const controller = new AbortController()
    let busy = false
    let queued = false
    async function run() {
      if (controller.signal.aborted) return
      if (busy) {
        queued = true
        return
      }
      busy = true
      try {
        do {
          queued = false
          await load(controller.signal)
        } while (queued && !controller.signal.aborted)
      } finally {
        busy = false
      }
    }
    const request = () => { void run() }
    requestRef.current = request
    request()
    // Recover missed invalidations and retention-driven removals.
    const timer = setInterval(request, 30_000)
    return () => {
      clearInterval(timer)
      controller.abort()
      requestRef.current = null
    }
  }, [ready, load])

  useEffect(() => {
    const old = previous.current
    previous.current = { refreshSignal, connected, retry }
    if (old.refreshSignal !== refreshSignal || old.connected !== connected || old.retry !== retry) {
      requestRef.current?.()
    }
  }, [refreshSignal, connected, retry])
}
