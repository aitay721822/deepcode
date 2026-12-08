import { useNavigate } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import type { Repo, ServerOption } from '../../../types/repo/repo'
import { HomePage } from '../HomePage'

vi.mock('@tanstack/react-router', () => ({ useNavigate: vi.fn() }))
vi.mock('../../Frame', () => ({ Frame: ({ children }: { children: ReactNode }) => children }))
vi.mock('../../session/session', () => ({ useSession: () => ({ can: () => true }) }))
vi.mock('../RepoCard', () => ({ RepoCard: ({ repo }: { repo: Repo }) => `${repo.owner}/${repo.name}` }))

const gitLab: ServerOption = { id: 'gitlab-id', name: 'GitLab', kind: 'gitlab', baseUrl: 'https://gitlab.example' }
const gitHub: ServerOption = { id: 'github-id', name: 'GitHub', kind: 'github', baseUrl: 'https://github.com' }
const path = 'group/subgroup/project'
const githubRepo: Repo = {
  id: 'existing-id',
  owner: 'acme',
  name: 'demo',
  url: 'https://github.com/acme/demo',
  provider: 'github',
  serverId: gitHub.id,
  serverName: gitHub.name,
  description: '',
  stars: 0,
  defaultBranch: 'main',
  trackedBranch: '',
  snapshot: null,
  job: null,
  permissions: [],
}

async function openHome(servers: ServerOption[], query = path, repos: Repo[] = []) {
  const navigate = vi.fn()
  vi.mocked(useNavigate).mockReturnValue(navigate)
  const post = vi.fn(async (_body: unknown) => Response.json({ id: 'imported-id' }, { status: 202 }))
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (url === '/api/servers') return Response.json(servers)
    if (url === '/api/repos' && init?.method === 'POST') return post(JSON.parse(String(init.body)))
    if (url === '/api/repos') return Response.json(repos)
    throw new Error(`Unexpected request: ${url}`)
  })
  await act(async () => {
    render(<HomePage />)
  })
  const input = screen.getByRole('textbox') as HTMLInputElement
  fireEvent.change(input, { target: { value: query } })
  return { input, navigate, post }
}

function submitSearch(input: HTMLInputElement) {
  if (!input.form) throw new Error('Search form not found')
  fireEvent.submit(input.form)
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it.each(['Add card', 'Enter'])(
  'imports a bare subgroup path on the sole GitLab server via %s when no repository matches',
  async (action) => {
    const { input, navigate, post } = await openHome([gitLab])
    expect(screen.queryByRole('combobox')).toBeNull()
    const card = screen.getByRole('button', { name: `新增 ${path}` })
    if (action === 'Enter') submitSearch(input)
    else fireEvent.click(card)
    await waitFor(() => expect(navigate).toHaveBeenCalledWith({ to: '/repos/$id', params: { id: 'imported-id' } }))
    expect(post).toHaveBeenCalledExactlyOnceWith({ url: path, serverId: gitLab.id })
  },
)

it('opens a visible match on form submit while still offering the bare-path import', async () => {
  const existing: Repo = {
    id: 'existing-id',
    owner: 'group/subgroup',
    name: 'project-tools',
    url: `${gitLab.baseUrl}/${path}-tools`,
    provider: 'gitlab',
    serverId: gitLab.id,
    serverName: gitLab.name,
    description: '',
    stars: 0,
    defaultBranch: 'main',
    trackedBranch: '',
    snapshot: null,
    job: null,
    permissions: [],
  }
  const { input, navigate, post } = await openHome([gitLab], path, [existing])
  expect(screen.getByText(`${path}-tools`)).toBeTruthy()
  expect(screen.getByRole('button', { name: `新增 ${path}` })).toBeTruthy()
  submitSearch(input)
  await waitFor(() => expect(navigate).toHaveBeenCalledWith({ to: '/repos/$id', params: { id: existing.id } }))
  expect(post).not.toHaveBeenCalled()
})

it('still lets the backend resolve full URLs by host', async () => {
  const { post } = await openHome([gitLab], `${gitLab.baseUrl}/${path}`)
  fireEvent.click(screen.getByRole('button', { name: '新增 gitlab.example/group/subgroup/project' }))
  await waitFor(() => expect(post).toHaveBeenCalledExactlyOnceWith({ url: `${gitLab.baseUrl}/${path}` }))
})

it.each(['demo', 'acme/demo', 'https://github.com/acme/dem'])(
  'opens the visible repository without importing on Enter for %s',
  async (query) => {
    const { input, navigate, post } = await openHome([gitHub], query, [githubRepo])
    expect(screen.getByText('acme/demo')).toBeTruthy()
    submitSearch(input)
    await waitFor(() => expect(navigate).toHaveBeenCalledWith({ to: '/repos/$id', params: { id: githubRepo.id } }))
    expect(post).not.toHaveBeenCalled()
  },
)

it('imports the typed URL from the Add card even when a repository matches', async () => {
  const query = 'https://github.com/acme/dem'
  const { navigate, post } = await openHome([gitHub], query, [githubRepo])
  expect(screen.getByText('acme/demo')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: '新增 github.com/acme/dem' }))
  await waitFor(() => expect(navigate).toHaveBeenCalledWith({ to: '/repos/$id', params: { id: 'imported-id' } }))
  expect(post).toHaveBeenCalledExactlyOnceWith({ url: query })
})

it.each([
  { name: 'no servers', servers: [] },
  { name: 'only GitHub', servers: [gitHub] },
  { name: 'multiple servers with no explicit selection', servers: [gitLab, gitHub] },
])('keeps a bare three-part path as a search with $name', async ({ servers }) => {
  const { post } = await openHome(servers)
  fireEvent.click(screen.getByRole('button', { name: '新增 Repository' }))
  expect(post).not.toHaveBeenCalled()
})
