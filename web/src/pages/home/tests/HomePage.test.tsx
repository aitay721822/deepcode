import { useNavigate } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import type { ServerOption } from '../../../types/repo/repo'
import { HomePage } from '../HomePage'

vi.mock(import('@tanstack/react-router'), async (importOriginal) => ({
  ...(await importOriginal()),
  useNavigate: vi.fn(),
}))
vi.mock('../../Frame', () => ({ Frame: ({ children }: { children: ReactNode }) => children }))
vi.mock('../../session/session', () => ({ useSession: () => ({ can: () => true }) }))

const gitLab: ServerOption = { id: 'gitlab-id', name: 'GitLab', kind: 'gitlab', baseUrl: 'https://gitlab.example' }
const gitHub: ServerOption = { id: 'github-id', name: 'GitHub', kind: 'github', baseUrl: 'https://github.com' }
const path = 'group/subgroup/project'

async function openHome(servers: ServerOption[], query = path) {
  const navigate = vi.fn()
  vi.mocked(useNavigate).mockReturnValue(navigate)
  const post = vi.fn(async (_body: unknown) => Response.json({ id: 'imported-id' }, { status: 202 }))
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (url === '/api/servers') return Response.json(servers)
    if (url === '/api/repos' && init?.method === 'POST') return post(JSON.parse(String(init.body)))
    if (url === '/api/repos') return Response.json([])
    throw new Error(`Unexpected request: ${url}`)
  })
  await act(async () => {
    render(<HomePage />)
  })
  fireEvent.change(screen.getByRole('textbox'), { target: { value: query } })
  return { navigate, post }
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('imports a bare subgroup path against the sole GitLab server without a picker', async () => {
  const { navigate, post } = await openHome([gitLab])
  expect(screen.queryByRole('combobox')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: `新增 ${path}` }))
  await waitFor(() => expect(navigate).toHaveBeenCalledWith({ to: '/repos/$id', params: { id: 'imported-id' } }))
  expect(post).toHaveBeenCalledExactlyOnceWith({ url: path, serverId: gitLab.id })
})

it('still lets the backend resolve full URLs by host', async () => {
  const { post } = await openHome([gitLab], `${gitLab.baseUrl}/${path}`)
  fireEvent.click(screen.getByRole('button', { name: '新增 gitlab.example/group/subgroup/project' }))
  await waitFor(() => expect(post).toHaveBeenCalledExactlyOnceWith({ url: `${gitLab.baseUrl}/${path}` }))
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
