import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { stringSearch } from '../../../../lib/routerSearch'
import { routeTree } from '../../../../routeTree.gen'
import type { JobRow, LogLine } from '../../../../types/admin/jobs'
import { SessionContext } from '../../../session/session'

vi.mock('../../../Frame', () => ({
  Frame: ({ children }: { children: ReactNode }) => children,
}))
vi.mock('../../../session/SessionProvider', () => ({
  SessionProvider: ({ children }: { children: ReactNode }) => (
    <SessionContext.Provider value={{ user: null, can: () => true, logout: vi.fn(), refresh: vi.fn() }}>
      {children}
    </SessionContext.Provider>
  ),
}))

const finished: JobRow = {
  id: 'a00000000000000000000003',
  kind: 'reindex',
  status: 'succeeded',
  repoId: 'a00000000000000000000001',
  repoOwner: 'acme',
  repoName: 'demo',
  commitSha: 'abcdef',
  stage: '',
  progress: 0,
  total: 0,
  error: '',
  attempts: 1,
  retries: 0,
  runAfter: '2026-12-08T12:00:00Z',
  createdAt: '2026-12-08T12:00:00Z',
  updatedAt: '2026-12-08T12:01:00Z',
}
const path = `/admin/jobs/${finished.id}`
const apiPath = `/api${path}`
const oldLog = {
  id: 3,
  line: 'Output from the first run',
  at: finished.updatedAt,
}
const oldTail = { ...oldLog, id: 4, line: 'Streamed tail from the first run' }

async function openJob() {
  const streams: OutputStream[] = []
  class OutputStream extends EventTarget {
    closed = false
    constructor(readonly url: string) {
      super()
      streams.push(this)
    }
    close() {
      this.closed = true
    }
    send(event: string, payload: unknown) {
      if (!this.closed) this.dispatchEvent(new MessageEvent(event, { data: JSON.stringify(payload) }))
    }
  }
  let detail: { job: JobRow; logs: LogLine[] } = {
    job: { ...finished, status: 'running', updatedAt: finished.createdAt },
    logs: [oldLog],
  }
  const fetch = vi.fn(async (url: string) => {
    if (url !== apiPath) throw new Error(`Unexpected request: ${url}`)
    return Response.json(detail)
  })
  vi.stubGlobal('EventSource', OutputStream)
  vi.stubGlobal('fetch', fetch)
  vi.stubGlobal('scrollTo', vi.fn())
  const router = createRouter({
    ...stringSearch,
    routeTree,
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  render(<RouterProvider router={router} />)
  await screen.findByText(oldLog.line)
  expect(streams.map((s) => s.url)).toEqual([`${apiPath}/output?after=3`])

  detail = { job: finished, logs: [oldLog] }
  act(() => {
    streams[0].send('log', oldTail)
    streams[0].send('end', finished)
  })
  await screen.findByText(oldTail.line)
  expect(streams[0].closed).toBe(true)
  expect(screen.queryByRole('button', { name: '停止' })).toBeNull()

  return {
    fetch,
    streams,
    setDetail: (next: typeof detail) => {
      detail = next
    },
  }
}

async function showTab() {
  const visibility = vi.spyOn(document, 'visibilityState', 'get')
  await act(async () => {
    visibility.mockReturnValue('hidden')
    document.dispatchEvent(new Event('visibilitychange'))
  })
  await act(async () => {
    visibility.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
  })
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('switches to a same-ID rerun on return, replacing logs and following its own cursor', async () => {
  const { fetch, streams, setDetail } = await openJob()
  const running = {
    ...finished,
    status: 'running' as const,
    updatedAt: '2026-12-08T12:02:00Z',
  }
  const freshLog = {
    id: 2,
    line: 'Output already saved for the rerun',
    at: running.updatedAt,
  }
  setDetail({ job: running, logs: [freshLog] })

  await showTab()

  expect(screen.getByRole('button', { name: '停止' })).toBeTruthy()
  expect(screen.queryByText(oldLog.line)).toBeNull()
  expect(screen.queryByText(oldTail.line)).toBeNull()
  expect(screen.getByText(freshLog.line)).toBeTruthy()
  expect(fetch).toHaveBeenCalledTimes(2)
  expect(streams.map((s) => s.url)).toEqual([`${apiPath}/output?after=3`, `${apiPath}/output?after=2`])
  const newLog = {
    id: oldTail.id,
    line: 'New streamed output with a reused ID',
    at: running.updatedAt,
  }
  act(() => streams[1].send('log', newLog))
  await screen.findByText(newLog.line)
})

it('revalidates an unchanged terminal run without reopening the stream or losing its tail', async () => {
  const { fetch, streams } = await openJob()

  await showTab()
  await showTab()

  expect(fetch).toHaveBeenCalledTimes(3)
  expect(streams).toHaveLength(1)
  expect(screen.getByText(oldTail.line)).toBeTruthy()
  expect(screen.queryByRole('button', { name: '停止' })).toBeNull()
})
