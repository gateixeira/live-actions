import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

let client: typeof import('./client')

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((done) => { resolve = done })
  return { promise, resolve }
}

function csrfResponse(token: string) {
  return { ok: true, json: async () => ({ token }) }
}

function dataResponse() {
  return { ok: true, json: async () => ({ repositories: [] }) }
}

describe('CSRF refresh coordination', () => {
  beforeEach(async () => {
    vi.resetModules()
    client = await import('./client')
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('cancels an in-flight CSRF refresh when its only waiter leaves', async () => {
    const controller = new AbortController()
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ status: 403 })
      .mockImplementationOnce((_url: string, options: RequestInit) => {
        return new Promise((_resolve, reject) => {
          options.signal?.addEventListener('abort', () => {
            reject(new DOMException('Request aborted', 'AbortError'))
          }, { once: true })
        })
      })
    vi.stubGlobal('fetch', fetchMock)

    const request = client.getCheckRunOptions(controller.signal)
    const rejected = expect(request).rejects.toMatchObject({ name: 'AbortError' })
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
    const sharedSignal = fetchMock.mock.calls[1][1].signal as AbortSignal
    expect(sharedSignal).not.toBe(controller.signal)
    expect(sharedSignal.aborted).toBe(false)
    controller.abort()
    await rejected
    expect(sharedSignal.aborted).toBe(true)
    expect(fetchMock).toHaveBeenCalledTimes(2)

    // A later request can create a new flight after the cancelled one settles.
    fetchMock.mockResolvedValueOnce({ status: 403 })
      .mockResolvedValueOnce(csrfResponse('recovered-token'))
      .mockResolvedValueOnce(dataResponse())
    await expect(client.getRepositories()).resolves.toEqual({ repositories: [] })
    expect(fetchMock).toHaveBeenCalledTimes(5)
  })

  it('still refreshes and retries ordinary requests without a signal', async () => {
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ status: 403 })
      .mockResolvedValueOnce(csrfResponse('fresh-token'))
      .mockResolvedValueOnce(dataResponse())
    vi.stubGlobal('fetch', fetchMock)

    await expect(client.getRepositories()).resolves.toEqual({ repositories: [] })
    expect(fetchMock).toHaveBeenCalledTimes(3)
    expect(fetchMock).toHaveBeenNthCalledWith(2, '/api/csrf', {
      credentials: 'same-origin',
      signal: expect.any(AbortSignal),
    })
    expect(fetchMock).toHaveBeenNthCalledWith(3, '/api/repositories', expect.objectContaining({
      headers: expect.objectContaining({ 'X-CSRF-Token': 'fresh-token' }),
    }))
  })

  it('does not adopt a token from an unsuccessful CSRF response', async () => {
    const json = vi.fn().mockResolvedValue({ token: 'invalid-token' })
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ status: 403 })
      .mockResolvedValueOnce({ ok: false, status: 500, json })
      .mockResolvedValueOnce({ ok: false, status: 403, statusText: 'Forbidden' })
    vi.stubGlobal('fetch', fetchMock)

    await expect(client.getRepositories()).rejects.toThrow('403 Forbidden')
    expect(json).not.toHaveBeenCalled()
    expect(fetchMock).toHaveBeenCalledTimes(3)
    const initialHeaders = fetchMock.mock.calls[0][1].headers
    expect(fetchMock.mock.calls[2][1].headers).toEqual(initialHeaders)
  })

  it('shares a single cookie rotation across concurrent 403 responses', async () => {
    const refresh = deferred<ReturnType<typeof csrfResponse>>()
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ status: 403 })
      .mockResolvedValueOnce({ status: 403 })
      .mockReturnValueOnce(refresh.promise)
      .mockResolvedValueOnce(dataResponse())
      .mockResolvedValueOnce(dataResponse())
    vi.stubGlobal('fetch', fetchMock)

    const first = client.getCheckRunOptions()
    const second = client.getRepositories()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3))
    expect(fetchMock.mock.calls.filter(([url]) => url === '/api/csrf')).toHaveLength(1)
    refresh.resolve(csrfResponse('shared-token'))
    await Promise.all([first, second])
    expect(fetchMock).toHaveBeenCalledTimes(5)
    for (const [, options] of fetchMock.mock.calls.slice(3)) {
      expect(options.headers['X-CSRF-Token']).toBe('shared-token')
    }
  })

  it('cancels only the departing caller while another still needs the refresh', async () => {
    const controller = new AbortController()
    const refresh = deferred<ReturnType<typeof csrfResponse>>()
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ status: 403 })
      .mockResolvedValueOnce({ status: 403 })
      .mockReturnValueOnce(refresh.promise)
      .mockResolvedValueOnce(dataResponse())
    vi.stubGlobal('fetch', fetchMock)

    const first = client.getCheckRunOptions(controller.signal)
    const rejected = expect(first).rejects.toMatchObject({ name: 'AbortError' })
    const second = client.getRepositories()
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(3))
    const sharedSignal = fetchMock.mock.calls[2][1].signal as AbortSignal
    controller.abort()
    await rejected
    expect(sharedSignal.aborted).toBe(false)
    refresh.resolve(csrfResponse('remaining-token'))
    await expect(second).resolves.toEqual({ repositories: [] })
    expect(fetchMock).toHaveBeenCalledTimes(4)
    expect(fetchMock).toHaveBeenLastCalledWith('/api/repositories', expect.objectContaining({
      headers: expect.objectContaining({ 'X-CSRF-Token': 'remaining-token' }),
    }))
  })

  it('does not rotate the cookie for a delayed 403 from a superseded token', async () => {
    const late = deferred<{ status: number }>()
    const fetchMock = vi.fn()
      .mockReturnValueOnce(late.promise)
      .mockResolvedValueOnce({ status: 403 })
      .mockResolvedValueOnce(csrfResponse('replacement-token'))
      .mockResolvedValueOnce(dataResponse())
      .mockResolvedValueOnce(dataResponse())
    vi.stubGlobal('fetch', fetchMock)

    const first = client.getCheckRunOptions()
    await client.getRepositories()
    late.resolve({ status: 403 })
    await first
    expect(fetchMock.mock.calls.filter(([url]) => url === '/api/csrf')).toHaveLength(1)
    expect(fetchMock).toHaveBeenCalledTimes(5)
    expect(fetchMock).toHaveBeenLastCalledWith('/api/external-checks/options', expect.objectContaining({
      headers: expect.objectContaining({ 'X-CSRF-Token': 'replacement-token' }),
    }))
  })

  it('coalesces concurrent initialization calls', async () => {
    const refresh = deferred<ReturnType<typeof csrfResponse>>()
    const fetchMock = vi.fn().mockReturnValueOnce(refresh.promise)
    vi.stubGlobal('fetch', fetchMock)

    const first = client.initCsrf()
    const second = client.initCsrf()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    refresh.resolve(csrfResponse('initial-token'))
    await Promise.all([first, second])
    await client.initCsrf()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it.each(['headers', 'body'] as const)('bounds a stalled %s and permits a later request', async (stage) => {
    vi.useFakeTimers()
    const stalled = deferred<unknown>()
    const fetchMock = vi.fn().mockReturnValueOnce(stage === 'headers'
      ? stalled.promise
      : Promise.resolve({ ok: true, json: () => stalled.promise }))
      .mockResolvedValueOnce(dataResponse())
    vi.stubGlobal('fetch', fetchMock)

    const request = client.getCheckRunOptions()
    const rejected = expect(request).rejects.toMatchObject({ name: 'TimeoutError' })
    await vi.advanceTimersByTimeAsync(15_000)
    await rejected
    expect(fetchMock.mock.calls[0][1].signal.aborted).toBe(true)
    await expect(client.getRepositories()).resolves.toEqual({ repositories: [] })
    stalled.resolve(dataResponse())
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('bounds initialization even when CSRF body parsing never settles', async () => {
    vi.useFakeTimers()
    const stalled = deferred<unknown>()
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ ok: true, json: () => stalled.promise })
      .mockResolvedValueOnce(csrfResponse('recovered'))
    vi.stubGlobal('fetch', fetchMock)
    const init = client.initCsrf()
    await vi.advanceTimersByTimeAsync(15_000)
    await init
    expect(fetchMock.mock.calls[0][1].signal.aborted).toBe(true)
    await client.initCsrf()
    stalled.resolve({ token: 'obsolete' })
    await Promise.resolve()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })
})
