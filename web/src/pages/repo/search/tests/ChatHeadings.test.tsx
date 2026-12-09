import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { cleanup, render, screen, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { stringSearch } from '../../../../lib/routerSearch'
import { routeTree } from '../../../../routeTree.gen'
import type { Repo } from '../../../../types/repo/repo'
import { SessionContext } from '../../../session/session'
import { ChatTurn } from '../ChatTurn'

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

it('keeps repeated footnote references and labels within their own Chat turn', () => {
  const turn = {
    question: 'What is the default?',
    answer: 'Use the default.[^same]\n\nAgain, use the default.[^same]\n\n[^same]: The default is five.',
    citations: [],
    sources: [],
    steps: [],
    status: 'done' as const,
    mode: 'fast' as const,
    drawn: 0,
  }
  const props = {
    turn,
    repo: { url: 'https://github.com/acme/demo' } as Repo,
    sha: 'abcdef0',
    selected: null,
    onCite: vi.fn(),
  }
  render(
    <>
      <ChatTurn {...props} index={0} />
      <ChatTurn {...props} index={1} />
    </>,
  )
  const target = (link: HTMLElement) => {
    const href = link.getAttribute('href') ?? ''
    expect(href).toMatch(/^#.+/)
    return document.getElementById(decodeURIComponent(href.slice(1)))
  }
  const turns = screen.getAllByRole('article')
  expect(turns).toHaveLength(2)
  for (const article of turns) {
    const answer = within(article)
    const refs = answer.getAllByRole('link', { name: '1' })
    const note = answer.getByRole('listitem')
    const back = within(note).getAllByRole('link')
    const label = answer.getByRole('heading', { name: 'Footnotes' })
    expect(refs).toHaveLength(2)
    expect(back).toHaveLength(2)
    refs.forEach((ref, i) => {
      expect.soft(target(ref)).toBe(note)
      expect.soft(target(back[i])).toBe(ref)
      expect.soft(document.getElementById(ref.getAttribute('aria-describedby') ?? '')).toBe(label)
    })
  }
})
