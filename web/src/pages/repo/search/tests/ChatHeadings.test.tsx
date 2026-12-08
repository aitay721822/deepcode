import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { cleanup, render, screen, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { stringSearch } from '../../../../lib/routerSearch'
import { routeTree } from '../../../../routeTree.gen'
import { SessionContext } from '../../../session/session'

vi.mock('../../../Frame', () => ({ Frame: ({ children }: { children: ReactNode }) => children }))
vi.mock('../../../session/SessionProvider', () => ({
  SessionProvider: ({ children }: { children: ReactNode }) => (
    <SessionContext.Provider value={{ user: null, can: () => true, logout: vi.fn(), refresh: vi.fn() }}>
      {children}
    </SessionContext.Provider>
  ),
}))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('links to the matching heading in each stored answer, even when both turns use the same heading', async () => {
  const repo = {
    id: 'a00000000000000000000002',
    owner: 'acme',
    name: 'demo',
    url: 'https://github.com/acme/demo',
    permissions: ['repo.read'],
  }
  const id = 'a00000000000000000000003'
  const answer = {
    role: 'assistant',
    content: 'See [Jump to renewal](#token-renewal).\n\n## Token renewal',
    citations: [],
  }
  const conversation = {
    id,
    repoId: repo.id,
    snapshotId: 'a00000000000000000000004',
    commitSha: 'abcdef0',
    messages: [
      { role: 'user', content: 'How does authentication work?' },
      answer,
      { role: 'user', content: 'How does the client refresh a token?' },
      answer,
    ],
  }
  vi.stubGlobal('fetch', async (url: string) => {
    if (url === `/api/repos/${repo.id}`) return Response.json(repo)
    if (url === `/api/conversations/${id}`) return Response.json(conversation)
    if (url === '/api/health') return Response.json({ chatModel: '', embeddingModel: '' })
    throw new Error(`Unexpected request: ${url}`)
  })
  vi.stubGlobal('scrollTo', vi.fn())
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: [`/repos/${repo.id}/search/${id}`] }),
    ...stringSearch,
  })
  render(<RouterProvider router={router} />)

  const turns = await screen.findAllByRole('article')
  expect(turns).toHaveLength(2)
  turns.forEach((turn, i) => {
    const answer = within(turn)
    const heading = answer.getByRole('heading', { name: 'Token renewal', level: i === 0 ? 2 : 3 })
    const href = answer.getByRole('link', { name: 'Jump to renewal' }).getAttribute('href') ?? ''
    expect(href).toMatch(/^#.+/)
    expect.soft(document.getElementById(decodeURIComponent(href.slice(1)))).toBe(heading)
  })
})
