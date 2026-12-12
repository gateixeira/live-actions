import { useEffect, useRef, useState } from 'react'
import type { MetricsUpdateEvent, WorkflowUpdateEvent } from '../api/types'

interface SSECallbacks {
  onMetricsUpdate?: (data: MetricsUpdateEvent) => void
  onWorkflowUpdate?: (data: WorkflowUpdateEvent) => void
  onExternalChecksUpdate?: () => void
}

export function useSSE(callbacks: SSECallbacks) {
  const cbRef = useRef(callbacks)
  useEffect(() => {
    cbRef.current = callbacks
  })
  const [connected, setConnected] = useState(false)

  useEffect(() => {
    let es: EventSource | null = null
    let retryDelay = 1000
    let retryTimer: ReturnType<typeof setTimeout> | null = null
    let cancelled = false

    function connect() {
      if (cancelled) return
      es = new EventSource('/events')

      es.onopen = () => {
        setConnected(true)
        retryDelay = 1000 // reset backoff on successful connection
      }

      es.addEventListener('message', (e) => {
        try {
          const outer = JSON.parse(e.data)
          // SSE can send either a raw object or a {type, data} wrapper
          if (typeof outer === 'object' && outer.type && outer.data) {
            const { type, data } = outer
            if (type === 'metrics_update') cbRef.current.onMetricsUpdate?.(data)
            if (type === 'workflow_update') cbRef.current.onWorkflowUpdate?.(data)
            if (type === 'external_checks_update') cbRef.current.onExternalChecksUpdate?.()
          }
        } catch {
          // ignore unparseable messages (e.g. initial "connected" string)
        }
      })

      es.onerror = () => {
        setConnected(false)
        es?.close()
        es = null
        // Reconnect with exponential backoff (max 30s)
        retryTimer = setTimeout(connect, retryDelay)
        retryDelay = Math.min(retryDelay * 2, 30_000)
      }
    }

    connect()

    return () => {
      cancelled = true
      if (retryTimer) clearTimeout(retryTimer)
      es?.close()
      setConnected(false)
    }
  }, [])

  return { connected }
}
