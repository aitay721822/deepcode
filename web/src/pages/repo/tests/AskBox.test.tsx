import { createMemoryHistory, createRouter, RouterProvider } from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { stringSearch } from '../../../lib/routerSearch'
import { routeTree } from '../../../routeTree.gen'
import { SessionContext } from '../../session/session'

vi.mock('../../Frame', () => ({ Frame: ({ children }: { children: ReactNode }) => children }))
vi.mock('../../session/SessionProvider', () => ({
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

const ref = { id: 'a00000000000000000000003', snapshotId: 'a00000000000000000000004', commitSha: 'abcdef0' }
const repo = {
  id: 'a00000000000000000000002',
  owner: 'acme',
  name: 'demo',
  url: 'https://github.com/acme/demo',
  permissions: ['repo.read', 'repo.chat'],
  snapshot: { id: ref.snapshotId, commitSha: ref.commitSha, indexedAt: '2026-01-01', wikiStatus: 'ready' },
}
const limitError = '問題長度必須為 1 到 4000 個字元'
const boundary = `${'長'.repeat(3999)}😀`

it.each([
  { form: 'repository', method: 'button' },
  { form: 'repository', method: 'Enter' },
  { form: 'follow-up', method: 'button' },
  { form: 'follow-up', method: 'Enter' },
])(
  'keeps an oversized $form draft editable after $method, then submits the trimmed boundary',
  async ({ form, method }) => {
    const repoPath = `/repos/${repo.id}`
    const followUp = form === 'follow-up'
    const path = followUp ? `${repoPath}/search/${ref.id}` : repoPath
    const requests: { question: string; conversationId: string }[] = []
    vi.stubGlobal('scrollTo', vi.fn())
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      if (url === `/api${repoPath}`) return Response.json(repo)
      if (url === `/api${repoPath}/wiki`) return Response.json({ pages: [] })
      if (url === `/api/conversations/${ref.id}`) {
        return Response.json({
          ...ref,
          repoId: repo.id,
          messages: [
            { role: 'user', content: 'Where is this configured?' },
            { role: 'assistant', content: 'In settings.', citations: [] },
          ],
        })
      }
      if (url === '/api/health') return Response.json({ chatModel: 'fixture-model' })
      if (url === '/api/chat/stream') {
        const { question, conversationId } = JSON.parse(String(init?.body))
        requests.push({ question, conversationId })
        const tooLong = [...question].length > 4000
        const data = tooLong ? { message: limitError } : { content: 'Accepted at the limit.', citations: [] }
        return new Response(`event: ${tooLong ? 'error' : 'done'}\ndata: ${JSON.stringify(data)}\n\n`, {
          headers: { 'Content-Type': 'text/event-stream' },
        })
      }
      throw new Error(`Unexpected request: ${url}`)
    })
    const router = createRouter({
      ...stringSearch,
      routeTree,
      history: createMemoryHistory({ initialEntries: [path] }),
    })
    render(<RouterProvider router={router} />)
    if (followUp) await screen.findByText('In settings.')
    const input = await screen.findByRole<HTMLTextAreaElement>('textbox', {
      name: followUp ? '繼續追問' : '針對 acme/demo 提問',
    })
    await waitFor(() => expect(input.disabled).toBe(false))
    const submit = () => {
      if (method === 'Enter') fireEvent.keyDown(input, { key: 'Enter' })
      else fireEvent.click(screen.getByRole('button', { name: '送出' }))
    }
    const edit = (value: string) => fireEvent.change(input, { target: { value } })

    edit(' \t\n ')
    submit()
    expect(router.state.location.pathname).toBe(path)
    expect(requests).toEqual([])

    const oversized = ` \t${boundary}長\n `
    edit(oversized)
    expect(input.value).toBe(oversized)
    submit()
    await screen.findByText(limitError)
    expect(input.value).toBe(oversized)
    expect(input.disabled).toBe(false)
    expect(router.state.location.pathname).toBe(path)
    expect(requests).toEqual([])
    expect(screen.getByRole('alert').textContent).toBe(limitError)

    edit(` \t${boundary}\n `)
    expect(screen.queryByText(limitError)).toBeNull()
    submit()
    await screen.findByText('Accepted at the limit.')
    expect(requests).toEqual([{ question: boundary, conversationId: followUp ? ref.id : '' }])
    expect(screen.getByRole<HTMLTextAreaElement>('textbox', { name: '繼續追問' }).value).toBe('')
    expect(router.state.location.pathname).toBe(followUp ? path : `${repoPath}/search`)
  },
)
