import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
  useLocation,
} from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { stringSearch } from '../../../lib/routerSearch'
import type { Repo } from '../../../types/repo/repo'
import { HomePage } from '../HomePage'

vi.mock('../../Frame', () => ({ Frame: ({ children }: { children: ReactNode }) => children }))
vi.mock('../../session/session', () => ({ useSession: () => ({ can: () => true }) }))

const existing: Repo = {
  id: 'existing-id',
  owner: 'acme',
  name: 'existing',
  url: 'https://github.com/acme/existing',
  provider: 'github',
  serverId: 'github-id',
  serverName: 'GitHub',
  description: '',
  stars: 0,
  defaultBranch: 'main',
  trackedBranch: '',
  snapshot: null,
  job: null,
  permissions: [],
}
const imported = { ...existing, id: 'imported-id', name: 'new-repo' }
const importError = 'Provider unavailable'

async function startImport() {
  let finish!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => {
    finish = resolve
  })
  const post = vi.fn((_body: unknown) => pending)
  vi.stubGlobal('scrollTo', vi.fn())
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (url === '/api/repos' && init?.method === 'POST') return post(JSON.parse(String(init.body)))
    if (url === '/api/repos') return Response.json([existing])
    if (url === '/api/servers') return Response.json([])
    throw new Error(`Unexpected request: ${url}`)
  })

  const root = createRootRoute()
  const home = createRoute({ getParentRoute: () => root, path: '/', component: HomePage })
  const repo = createRoute({
    getParentRoute: () => root,
    path: '/repos/$id/',
    component: RepoDestination,
  })
  const router = createRouter({
    routeTree: root.addChildren([home, repo]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
    ...stringSearch,
  })
  render(<RouterProvider router={router} />)
  const input = await screen.findByRole('textbox')
  fireEvent.change(input, { target: { value: 'acme/new-repo' } })
  fireEvent.click(screen.getByRole('button', { name: '新增 acme/new-repo' }))
  expect(post).toHaveBeenCalledExactlyOnceWith({ url: 'acme/new-repo' })
  return { router, finish: (response = Response.json(imported, { status: 202 })) => act(async () => finish(response)) }
}

function RepoDestination() {
  const pathname = useLocation({ select: (location) => location.pathname })
  return <h1>{pathname}</h1>
}

async function openExistingRepo() {
  fireEvent.change(screen.getByRole('textbox'), { target: { value: '' } })
  fireEvent.click(await screen.findByRole('link', { name: /acme\/existing/ }))
  expect(await screen.findByRole('heading', { name: '/repos/existing-id' })).toBeTruthy()
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('keeps the repository opened while the Home import was pending', async () => {
  const { router, finish } = await startImport()
  await openExistingRepo()
  await finish()
  expect(router.state.location.pathname).toBe('/repos/existing-id')
})

it('does not redirect a new Home visit when an earlier visit’s import finishes', async () => {
  const { router, finish } = await startImport()
  await openExistingRepo()
  await act(async () => router.history.back())
  expect(await screen.findByRole('textbox')).toBeTruthy()
  await finish()
  expect(router.state.location.pathname).toBe('/')
})

it('opens the imported repository if the user stays on Home', async () => {
  const { finish } = await startImport()
  await finish()
  expect(await screen.findByRole('heading', { name: '/repos/imported-id' })).toBeTruthy()
})

it('shows the import error and lets the user retry if they stay on Home', async () => {
  const { router, finish } = await startImport()
  await finish(Response.json({ error: importError }, { status: 502 }))
  expect((await screen.findByRole('alert')).textContent).toBe(importError)
  expect(screen.getByRole('button', { name: '新增 acme/new-repo' }).getAttribute('aria-disabled')).toBeNull()
  expect(router.state.location.pathname).toBe('/')
})
