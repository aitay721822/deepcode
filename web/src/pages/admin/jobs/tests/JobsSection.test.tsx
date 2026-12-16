import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { getJob, listJobs, watchJobs } from '../../../../api/admin/jobs'
import { stringSearch } from '../../../../lib/routerSearch'
import { routeTree } from '../../../../routeTree.gen'
import type { JobRow } from '../../../../types/admin/jobs'
import { SessionContext } from '../../../session/session'

vi.mock('../../../../api/admin/jobs', () => ({
  listJobs: vi.fn(),
  getJob: vi.fn(),
  watchJobs: vi.fn(() => () => {}),
  watchJobOutput: () => () => {},
}))
vi.mock('../../../Frame', () => ({ Frame: ({ children }: { children: ReactNode }) => children }))
vi.mock('../../../session/SessionProvider', () => ({
  SessionProvider: ({ children }: { children: ReactNode }) => (
    <SessionContext.Provider value={{ user: null, can: () => true, logout: vi.fn(), refresh: vi.fn() }}>
      {children}
    </SessionContext.Provider>
  ),
}))

const job = (id: string, repoName: string, status: JobRow['status']) =>
  ({
    id,
    kind: 'index',
    status,
    repoId: 'r',
    repoOwner: 'acme',
    repoName,
    stage: '',
    progress: 0,
    total: 0,
    error: '',
    attempts: 1,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  }) as JobRow
const done = job('a00000000000000000000001', 'done', 'succeeded')
const broken = job('a00000000000000000000002', 'broken', 'failed')

beforeAll(() => {
  // What Radix Select reaches for, which jsdom lacks.
  Element.prototype.hasPointerCapture = () => false
  Element.prototype.releasePointerCapture = () => {}
  Element.prototype.scrollIntoView = () => {}
})

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  vi.unstubAllGlobals()
})

beforeEach(() => vi.stubGlobal('scrollTo', vi.fn()))

it('keeps the status filter through a job and back, by its link or the browser', async () => {
  vi.mocked(listJobs).mockImplementation(async (status) => [done, broken].filter((j) => !status || j.status === status))
  vi.mocked(getJob).mockResolvedValue({ job: done, logs: [] })
  const router = createRouter({ routeTree, history: createMemoryHistory({ initialEntries: ['/admin/jobs'] }) })
  render(<RouterProvider router={router} />)
  await screen.findByText('acme/broken')

  const filter = screen.getByRole('combobox', { name: '狀態' })
  fireEvent.pointerDown(filter, { button: 0, pointerType: 'mouse' })
  fireEvent.click(await screen.findByRole('option', { name: '完成' }))
  await act(async () => {}) // the filtered list loads
  expect(screen.queryByText('acme/broken')).toBeNull()

  fireEvent.click(screen.getByRole('link', { name: 'acme/done' }))
  await screen.findByRole('heading', { name: 'acme/done' })
  fireEvent.click(within(screen.getByRole('main')).getByRole('link', { name: '工作' }))
  await screen.findByRole('link', { name: 'acme/done' })
  await act(async () => {})
  expect(screen.getByRole('combobox', { name: '狀態' }).textContent).toBe('完成')
  expect(screen.queryByText('acme/broken')).toBeNull()
  expect(router.state.location.search).toEqual({ status: 'succeeded' })

  fireEvent.click(screen.getByRole('link', { name: 'acme/done' }))
  await screen.findByRole('heading', { name: 'acme/done' })
  await act(async () => router.history.back()) // the browser's Back, not the page's link
  await screen.findByRole('link', { name: 'acme/done' })
  await act(async () => {})
  expect(screen.getByRole('combobox', { name: '狀態' }).textContent).toBe('完成')
  expect(screen.queryByText('acme/broken')).toBeNull()
})

it('drops a live job that finished while the stream was disconnected from the running list', async () => {
  vi.mocked(listJobs).mockResolvedValue([])
  const router = createRouter({
    ...stringSearch,
    routeTree,
    history: createMemoryHistory({ initialEntries: ['/admin/jobs?status=running'] }),
  })
  render(<RouterProvider router={router} />)
  await screen.findByText('沒有執行中的工作。')

  const stream = vi.mocked(watchJobs).mock.lastCall
  if (!stream) throw new Error('Job stream did not open')
  const [emitJob, emitState] = stream
  act(() => {
    emitState('open')
    emitJob(job('a00000000000000000000003', 'in-flight', 'running'))
  })
  expect(screen.getByRole('link', { name: 'acme/in-flight' })).toBeTruthy()

  act(() => emitState('retrying'))
  await act(async () => emitState('open'))

  expect(vi.mocked(listJobs).mock.calls).toEqual([['running'], ['running']])
  expect(screen.queryByRole('link', { name: 'acme/in-flight' })).toBeNull()
  expect(screen.getByText('沒有執行中的工作。')).toBeTruthy()
})

async function completedWindow(count: number) {
  const jobs = Array.from({ length: count }, (_, i) => ({
    ...done,
    id: `a${String(i + 1).padStart(23, '0')}`,
    repoName: `job-${i + 1}`,
    createdAt: new Date(Date.UTC(2026, 0, 1, 0, 0, count - i)).toISOString(),
  }))
  const list = vi.mocked(listJobs).mockResolvedValueOnce(jobs.slice(0, 100))
  const router = createRouter({
    ...stringSearch,
    routeTree,
    history: createMemoryHistory({ initialEntries: ['/admin/jobs?status=succeeded'] }),
  })
  render(<RouterProvider router={router} />)
  await screen.findByText('acme/job-100')
  const stream = vi.mocked(watchJobs).mock.lastCall
  if (!stream) throw new Error('Job stream did not open')
  return { jobs, list, emit: stream[0] }
}

const shown = (n: number) => screen.queryByText(`acme/job-${n}`)
const rowCount = () => screen.getAllByText(/^acme\/job-/).length
const requeue = (row: JobRow): JobRow => ({ ...row, status: 'queued', updatedAt: '2026-01-01T00:01:00Z' })

it('backfills the 101st completed job when a displayed job is requeued live', async () => {
  const { jobs, list, emit } = await completedWindow(101)
  expect(rowCount()).toBe(100)
  expect(shown(101)).toBeNull()
  list.mockResolvedValue(jobs.slice(1))

  await act(async () => emit(requeue(jobs[0])))

  expect(shown(1)).toBeNull()
  expect(shown(101)).not.toBeNull()
  expect(rowCount()).toBe(100)
  expect(list.mock.calls).toEqual([['succeeded'], ['succeeded']])
})

it('settles on 99 completed jobs after one backfill when no replacement exists', async () => {
  const { jobs, list, emit } = await completedWindow(100)
  list.mockResolvedValue(jobs.slice(1))

  await act(async () => emit(requeue(jobs[0])))
  expect(shown(1)).toBeNull()
  expect(rowCount()).toBe(99)
  expect(list.mock.calls).toEqual([['succeeded'], ['succeeded']])

  await act(async () => emit({ ...requeue(jobs[0]), status: 'running', progress: 1 }))
  expect(list).toHaveBeenCalledTimes(2)
  expect(rowCount()).toBe(99)
})

it('coalesces live changes and keeps newer SSE rows over an in-flight backfill', async () => {
  const { jobs, list, emit } = await completedWindow(102)
  let resolveReply!: (rows: JobRow[]) => void
  list.mockReturnValue(
    new Promise((resolve) => {
      resolveReply = resolve
    }),
  )

  await act(async () => {
    emit(requeue(jobs[0]))
    emit(requeue(jobs[1]))
  })
  expect(list.mock.calls).toEqual([['succeeded'], ['succeeded']])
  expect(rowCount()).toBe(98)

  await act(async () => emit({ ...jobs[2], attempts: 2, updatedAt: '2026-01-01T00:02:00Z' }))
  expect(list).toHaveBeenCalledTimes(2)
  await act(async () => resolveReply(jobs.slice(2)))

  expect(rowCount()).toBe(100)
  expect(shown(101)).not.toBeNull()
  expect(shown(102)).not.toBeNull()
  const updatedRow = shown(3)?.closest('tr')
  expect(updatedRow?.cells[4].textContent).toBe('2')
  expect(list).toHaveBeenCalledTimes(2)
})

it('uses a locally known replacement and does not refetch for ordinary progress', async () => {
  const { jobs, list, emit } = await completedWindow(101)

  await act(async () => emit({ ...jobs[0], progress: 1, updatedAt: '2026-01-01T00:01:00Z' }))
  expect(rowCount()).toBe(100)
  expect(list).toHaveBeenCalledTimes(1)

  await act(async () => emit(jobs[100]))
  expect(shown(101)).toBeNull()
  await act(async () => emit(requeue(jobs[0])))

  expect(shown(1)).toBeNull()
  expect(shown(101)).not.toBeNull()
  expect(rowCount()).toBe(100)
  expect(list).toHaveBeenCalledTimes(1)
})
