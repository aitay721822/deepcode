import { act, cleanup, render, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { Repo } from '../../../../types/repo/repo'
import { WikiArticle } from '../WikiArticle'

vi.mock('../../../../components/source/diagram/Mermaid', () => ({ Mermaid: () => null }))

const scrollIntoView = vi.fn()
const page = { slug: 'overview', title: 'Overview', content: '## Intro\n\n## Details', citations: [] }
const props = { page, repo: {} as Repo, writing: false, onToc: vi.fn(), onCite: vi.fn() }

beforeEach(() => {
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => callback(0))
  scrollIntoView.mockClear()
  HTMLElement.prototype.scrollIntoView = scrollIntoView
  window.history.replaceState(null, '', '/#h-details')
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('waits for loading fonts before scrolling to the final heading position', async () => {
  let ready!: () => void
  Object.defineProperty(document, 'fonts', {
    configurable: true,
    value: { status: 'loading', ready: new Promise<void>((resolve) => (ready = resolve)) },
  })
  render(<WikiArticle {...props} />)
  expect(scrollIntoView).not.toHaveBeenCalled()
  await act(async () => ready())
  expect(scrollIntoView).toHaveBeenCalledTimes(1)
  Object.defineProperty(document, 'fonts', { configurable: true, value: undefined })
})

it('scrolls to the fragment after assigning heading ids', () => {
  render(<WikiArticle {...props} />)
  expect(scrollIntoView).toHaveBeenCalledTimes(1)
  expect(scrollIntoView.mock.instances[0]).toBe(document.getElementById('h-details'))
})

it('uses a linked heading’s text without its displayed host for the fragment and outline', () => {
  window.history.replaceState(null, '', '/#h-server-settings')
  const onToc = vi.fn()
  const content = '[Jump to settings](#server-settings)\n\n## [Server *settings*](https://example.com/settings)'
  const { getByRole } = render(
    <WikiArticle
      {...props}
      page={{ ...page, content }}
      repo={{ url: 'https://github.com/acme/demo' } as Repo}
      onToc={onToc}
    />,
  )
  const heading = getByRole('heading', { level: 2 })
  expect(heading.id).toBe('h-server-settings')
  expect(heading.textContent).toBe('Server settings (example.com)')
  expect(getByRole('link', { name: 'Jump to settings' }).getAttribute('href')).toBe(`#${heading.id}`)
  expect(onToc).toHaveBeenCalledWith([{ id: heading.id, text: 'Server settings', level: 2 }])
  expect(scrollIntoView).toHaveBeenCalledExactlyOnceWith({ block: 'start' })
  expect(scrollIntoView.mock.instances[0]).toBe(heading)
})

it('waits for content and does not repeat the scroll on a callback rerender', () => {
  const { rerender } = render(<WikiArticle {...props} page={{ ...page, content: '' }} />)
  expect(scrollIntoView).not.toHaveBeenCalled()
  rerender(<WikiArticle {...props} />)
  expect(scrollIntoView).toHaveBeenCalledTimes(1)
  rerender(<WikiArticle {...props} onToc={vi.fn()} />)
  expect(scrollIntoView).toHaveBeenCalledTimes(1)
})

it.each(['', '#missing', '#%E0%A4%A'])('ignores an absent or unmatched fragment: %s', (hash) => {
  window.history.replaceState(null, '', `/${hash}`)
  render(<WikiArticle {...props} />)
  expect(scrollIntoView).not.toHaveBeenCalled()
})

it('gives deeper headings ids outside the outline, after the outline keeps its own', () => {
  const onToc = vi.fn()
  const content =
    '#### Details\n\n## Intro\n\n### Setup\n\n##### Flags\n\n###### Notes\n\n## Details\n\n[flags](#flags)'
  render(
    <WikiArticle
      {...props}
      page={{ ...page, content }}
      repo={{ url: 'https://github.com/acme/demo' } as Repo}
      onToc={onToc}
    />,
  )
  const id = (level: string) => [...document.querySelectorAll(level)].map((h) => h.id)
  expect(onToc).toHaveBeenLastCalledWith([
    { id: 'h-intro', text: 'Intro', level: 2 },
    { id: 'h-setup', text: 'Setup', level: 3 },
    { id: 'h-details', text: 'Details', level: 2 },
  ])
  expect([id('h4'), id('h5'), id('h6')]).toEqual([['h-details-1'], ['h-flags'], ['h-notes']])
  expect(document.querySelector('a[href="#h-flags"]')).not.toBeNull()
})

it('scrolls to a deeper heading the fragment names', () => {
  window.history.replaceState(null, '', '/#h-flags')
  render(<WikiArticle {...props} page={{ ...page, content: '## Intro\n\n#### Flags' }} />)
  expect(scrollIntoView).toHaveBeenCalledTimes(1)
  expect(scrollIntoView.mock.instances[0]).toBe(document.getElementById('h-flags'))
})

it('links a Wiki footnote and its return anchor without rewriting an ordinary heading link', () => {
  const content = '[Setup](#setup)\n\n## Setup\n\nUse the default.[^default]\n\n[^default]: The default is five.'
  const onToc = vi.fn()
  const renderPage = () =>
    render(
      <WikiArticle
        {...props}
        page={{ ...page, content }}
        repo={{ url: 'https://github.com/acme/demo' } as Repo}
        onToc={onToc}
      />,
    )
  const { getByRole, unmount } = renderPage()
  const target = (link: HTMLElement) => {
    const href = link.getAttribute('href') ?? ''
    expect(href).toMatch(/^#.+/)
    return document.getElementById(decodeURIComponent(href.slice(1)))
  }
  const heading = getByRole('heading', { name: 'Setup' })
  expect(target(getByRole('link', { name: 'Setup' }))).toBe(heading)

  const reference = getByRole('link', { name: '1' })
  const note = getByRole('listitem')
  expect(note.textContent).toContain('The default is five.')
  const back = within(note).getByText('↩')
  expect.soft(target(reference)).toBe(note)
  expect.soft(target(back)).toBe(reference)
  expect.soft(reference.hasAttribute('data-footnote-ref')).toBe(true)
  expect.soft(back.hasAttribute('data-footnote-backref')).toBe(true)
  expect.soft(back.getAttribute('aria-label')).toBe('Back to reference 1')
  const label = getByRole('heading', { name: 'Footnotes' })
  expect.soft(document.getElementById(reference.getAttribute('aria-describedby') ?? '')).toBe(label)
  expect.soft(onToc).toHaveBeenLastCalledWith([{ id: heading.id, text: 'Setup', level: 2 }])

  const hash = reference.getAttribute('href') ?? ''
  unmount()
  window.history.replaceState(null, '', `/${hash}`)
  const reopened = renderPage()
  expect(reopened.getByRole('link', { name: '1' }).getAttribute('href')).toBe(hash)
  expect(scrollIntoView).toHaveBeenCalledTimes(1)
  expect(scrollIntoView.mock.instances[0]).toBe(reopened.getByRole('listitem'))
})
