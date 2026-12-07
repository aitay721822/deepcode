import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { getConversation } from '../../../../api/repo/chat'
import { getFile } from '../../../../api/repo/code'
import { getHealth } from '../../../../api/repo/repos'
import type { Repo } from '../../../../types/repo/repo'
import { useRepo } from '../../../useRepo'
import { SearchPage } from '../SearchPage'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children }: { children: ReactNode }) => <a href="/">{children}</a>,
  useLocation: () => ({}),
  useNavigate: () => vi.fn(),
}))
vi.mock('../../../Frame', () => ({ Frame: ({ children }: { children: ReactNode }) => children }))
vi.mock('../../../../api/repo/chat', () => ({ getConversation: vi.fn(), streamChat: vi.fn() }))
vi.mock('../../../../api/repo/code', () => ({ getFile: vi.fn() }))
vi.mock('../../../../api/repo/repos', () => ({ getHealth: vi.fn() }))
vi.mock('../../../useRepo', () => ({ useRepo: vi.fn() }))

const repo = {
  id: 'r1',
  owner: 'acme',
  name: 'app',
  provider: 'github',
  url: 'https://github.com/acme/app',
  permissions: ['repo.chat'],
} as unknown as Repo

function mockDesktop() {
  vi.stubGlobal(
    'matchMedia',
    vi.fn((query: string) => ({
      matches: query === '(min-width: 900px)',
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })),
  )
}

function setup() {
  mockDesktop()
  vi.mocked(getHealth).mockResolvedValue({ status: 'ok', chatModel: 'gpt', embeddingModel: '' })
  vi.mocked(useRepo).mockReturnValue({ data: repo, reload: vi.fn() } as unknown as ReturnType<typeof useRepo>)
  vi.mocked(getFile).mockResolvedValue({
    path: 'main.go',
    content: 'package main\n'.repeat(60),
    language: 'go',
    commitSha: 'abcdef1',
  })
}

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  vi.unstubAllGlobals()
})

it('scrolls back to the cited line on repeat click of the same citation chip', async () => {
  setup()
  vi.mocked(getConversation).mockResolvedValue({
    id: 'c1',
    repoId: 'r1',
    snapshotId: 's1',
    commitSha: 'abcdef1',
    title: 'Startup',
    messages: [
      { id: 'm1', role: 'user', content: 'Where does it start?', citations: [] },
      {
        id: 'm2',
        role: 'assistant',
        content: 'Entry point is [main.go:25-30](https://github.com/acme/app/blob/abcdef1/main.go#L25-L30).',
        citations: [{ path: 'main.go', startLine: 25, endLine: 30 }],
      },
    ],
  })

  render(<SearchPage id="r1" conversationId="c1" />)
  const code = await screen.findByRole('region', { name: 'main.go' })
  code.style.lineHeight = '20px'

  const chip = screen.getByRole('button', { name: /main\.go/ })
  // Scroll away from the auto-selected citation, then click the same citation chip again.
  code.scrollTop = 0
  fireEvent.click(chip)
  // Line 25 should be revealed with 4 lines of context above: (25 - 4) * 20 = 420.
  expect(code.scrollTop).toBe(420)

  // Scroll away a second time and repeat-click again.
  code.scrollTop = 10
  fireEvent.click(chip)
  expect(code.scrollTop).toBe(420)
  expect(getFile).toHaveBeenCalledTimes(1)
})

it('scrolls back to the cited line on repeat click of the same Codemap node', async () => {
  setup()
  vi.mocked(getConversation).mockResolvedValue({
    id: 'c2',
    repoId: 'r1',
    snapshotId: 's1',
    commitSha: 'abcdef1',
    title: 'Map',
    messages: [
      { id: 'm1', role: 'user', content: 'Map the entry point', citations: [] },
      {
        id: 'm2',
        role: 'assistant',
        content: '',
        citations: [{ path: 'main.go', startLine: 25, endLine: 25 }],
        codemap: {
          title: 'Entry flow',
          description: '',
          traces: [
            {
              id: '1',
              title: 'Startup',
              description: '',
              guide: '',
              locations: [
                {
                  id: '1a',
                  title: 'Run main',
                  description: '',
                  path: 'main.go',
                  line: 25,
                  code: 'func main() {}',
                },
              ],
            },
          ],
        },
      },
    ],
  })

  render(<SearchPage id="r1" conversationId="c2" />)
  const code = await screen.findByRole('region', { name: 'main.go' })
  code.style.lineHeight = '20px'

  const node = screen.getByRole('button', { name: /Run main/ })
  code.scrollTop = 0
  fireEvent.click(node)
  expect(code.scrollTop).toBe(420)

  code.scrollTop = 10
  fireEvent.click(node)
  expect(code.scrollTop).toBe(420)
  expect(getFile).toHaveBeenCalledTimes(1)
})
