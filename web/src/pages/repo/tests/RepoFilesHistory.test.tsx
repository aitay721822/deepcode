import { createBrowserHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { getFile, listFiles, searchSymbols } from '../../../api/repo/code'
import { getWiki } from '../../../api/repo/wiki'
import { stringSearch } from '../../../lib/routerSearch'
import { Route } from '../../routes/repos/$id.index'
import { useRepo } from '../../useRepo'

vi.mock('../../Frame', () => ({ Frame: ({ children }: { children: ReactNode }) => children }))
vi.mock('../../useRepo', () => ({ useRepo: vi.fn() }))
vi.mock('../../../api/repo/code', () => ({ getFile: vi.fn(), listFiles: vi.fn(), searchSymbols: vi.fn() }))
vi.mock('../../../api/repo/wiki', () => ({ getWiki: vi.fn() }))
vi.mock('../search/useChatModel', () => ({ useChatModel: () => ({ ready: true }) }))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  delete (HTMLElement.prototype as Partial<HTMLElement>).scrollIntoView
})

function openRepo(page?: string) {
  const id = 'kpvfxnyjieu4gmf4qxkhl0h5'
  vi.mocked(useRepo).mockReturnValue({
    data: {
      id,
      owner: 'acme',
      name: 'demo',
      url: 'https://github.com/acme/demo',
      provider: 'github',
      serverId: 'github',
      serverName: 'GitHub',
      description: '',
      stars: 0,
      defaultBranch: 'main',
      trackedBranch: '',
      permissions: [],
      snapshot: {
        id: 's1',
        commitSha: 'abc',
        indexedAt: '2026-01-01',
        wikiStatus: 'ready',
        embeddingModel: '',
        fileCount: 1,
        chunkCount: 1,
      },
      job: null,
    },
    error: undefined,
    status: undefined,
    loading: false,
    reload: vi.fn(),
  })
  vi.mocked(getWiki).mockResolvedValue({
    snapshotId: 's1',
    commitSha: 'abc',
    indexedAt: '',
    status: 'ready',
    pages: [
      { slug: 'overview', title: 'Overview', content: '## Details', citations: [] },
      { slug: 'server', title: 'Server', content: '## Details', citations: [] },
    ],
  })
  vi.mocked(listFiles).mockResolvedValue([{ path: 'main.go', language: 'go', lines: 1, size: 12 }])
  vi.mocked(getFile).mockResolvedValue({ path: 'main.go', content: 'package main', language: 'go', commitSha: 'abc' })
  vi.mocked(searchSymbols).mockResolvedValue([
    { name: 'main', qualifiedName: 'main', kind: 'function', path: 'main.go', startLine: 1, endLine: 1, signature: '' },
  ])
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener: vi.fn(), addListener: vi.fn() }))
  vi.stubGlobal('scrollTo', vi.fn())
  const scrollIntoView = vi.fn()
  HTMLElement.prototype.scrollIntoView = scrollIntoView
  window.history.replaceState(null, '', `/repos/${id}${page ? `?page=${page}` : ''}`)
  const history = createBrowserHistory()
  const root = createRootRoute()
  const repoRoute = Route.update({
    id: '/repos/$id/',
    path: '/repos/$id/',
    getParentRoute: () => root,
  } as Parameters<typeof Route.update>[0])
  const router = createRouter({ routeTree: root.addChildren([repoRoute]), history, ...stringSearch })
  render(<RouterProvider router={router} />)
  return { history, scrollIntoView }
}

it('restores the Files tab and symbol search after going back from a result', async () => {
  const { history } = openRepo()
  fireEvent.click(await screen.findByRole('link', { name: 'Details' }, { timeout: 3000 }))
  await waitFor(() => expect(window.location.hash).toBe('#h-details'))
  const filesTab = screen.getByRole('tab', { name: '檔案' })
  fireEvent.mouseDown(filesTab, { button: 0 })
  const input = (await screen.findByRole('textbox', { name: '搜尋 Symbol' })) as HTMLInputElement
  expect(window.location.hash).toBe('#h-details')
  input.focus()
  fireEvent.change(input, { target: { value: '13' } })
  await waitFor(() => expect(window.location.search).toContain('symbol=13'))
  fireEvent.change(input, { target: { value: '123', selectionStart: 2, selectionEnd: 2 } })
  await waitFor(() => expect(window.location.search).toContain('symbol=123'))
  expect(input.selectionStart).toBe(2)
  expect(input.selectionEnd).toBe(2)
  expect(window.location.hash).toBe('#h-details')
  fireEvent.click(await screen.findByRole('button', { name: /main\.go:1/ }))
  expect(await screen.findByRole('heading', { name: 'main.go' })).toBeTruthy()
  expect(window.location.hash).toBe('')

  history.back()
  await waitFor(() => expect(window.location.search).not.toContain('file='))
  await waitFor(() => expect(filesTab.getAttribute('aria-selected')).toBe('true'))
  expect(window.location.hash).toBe('#h-details')
  expect(input.value).toBe('123')
  expect(await screen.findByRole('button', { name: /main\.go:1/ })).toBeTruthy()
})

it('restores the Wiki heading after opening a file and switching back to Wiki', async () => {
  const { history, scrollIntoView } = openRepo('server')
  fireEvent.click(await screen.findByRole('link', { name: 'Details' }, { timeout: 3000 }))
  await waitFor(() => expect(window.location.hash).toBe('#h-details'))

  fireEvent.mouseDown(screen.getByRole('tab', { name: '檔案' }), { button: 0 })
  await screen.findByRole('textbox', { name: '搜尋 Symbol' })
  fireEvent.mouseDown(screen.getByRole('tab', { name: 'Wiki' }), { button: 0 })
  await waitFor(() => expect(window.location.search).toBe('?page=server'))
  expect(window.location.hash).toBe('#h-details')

  fireEvent.mouseDown(screen.getByRole('tab', { name: '檔案' }), { button: 0 })
  const input = await screen.findByRole('textbox', { name: '搜尋 Symbol' })
  fireEvent.change(input, { target: { value: 'main' } })
  await waitFor(() => expect(window.location.search).toContain('symbol=main'))
  fireEvent.click(await screen.findByRole('button', { name: /main\.go:1/ }))
  expect(await screen.findByRole('heading', { name: 'main.go' })).toBeTruthy()
  expect(screen.queryByRole('heading', { name: 'Details' })).toBeNull()
  expect(window.location.hash).toBe('')
  fireEvent.change(input, { target: { value: 'other' } })
  await waitFor(() => expect(window.location.search).toContain('symbol=other'))

  history.back()
  await screen.findByRole('heading', { name: 'Details' })
  history.forward()
  await screen.findByRole('heading', { name: 'main.go' })
  expect(screen.queryByRole('heading', { name: 'Details' })).toBeNull()
  scrollIntoView.mockClear()

  fireEvent.mouseDown(screen.getByRole('tab', { name: 'Wiki' }), { button: 0 })
  const heading = await screen.findByRole('heading', { name: 'Details' })
  expect(window.location.search).toBe('?page=server')
  expect(window.location.hash).toBe('#h-details')
  await waitFor(() => expect(scrollIntoView.mock.instances).toContain(heading))

  fireEvent.click(screen.getByRole('link', { name: 'Overview' }))
  await screen.findByRole('heading', { name: 'Overview', level: 1 })
  expect(window.location.hash).toBe('')
})
