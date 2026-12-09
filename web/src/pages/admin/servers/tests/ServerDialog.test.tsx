import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { GitServer } from '../../../../types/admin/servers'
import { ServerDialog } from '../ServerDialog'

const authorizedServer: GitServer = {
  id: 'example-gitlab',
  name: 'Example GitLab',
  kind: 'gitlab',
  baseUrl: 'https://gitlab.example.test',
  apiUrl: 'https://gitlab.example.test/api/v4',
  hasToken: true,
  hasClientSecret: true,
  clientId: 'example-app',
  repositoryCount: 0,
  createdAt: '2026-12-01',
}

beforeEach(() => {
  HTMLElement.prototype.scrollIntoView = vi.fn()
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  )
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(null, { status: 204 })))
})

afterEach(() => {
  cleanup()
  delete (HTMLElement.prototype as Partial<HTMLElement>).scrollIntoView
  vi.unstubAllGlobals()
})

it.each([true, false])('accepts a replacement token when leaving OAuth (cancel checked: %s)', async (clearFirst) => {
  const onSaved = vi.fn()
  render(<ServerDialog open server={authorizedServer} onClose={vi.fn()} onSaved={onSaved} />)
  const cancel = screen.getByRole('checkbox', { name: /取消授權/ })
  if (clearFirst) fireEvent.click(cancel)
  expect(cancel.getAttribute('aria-checked')).toBe(String(clearFirst))

  fireEvent.keyDown(screen.getByRole('combobox', { name: '驗證方式' }), { key: 'Enter' })
  fireEvent.keyDown(await screen.findByRole('option', { name: '存取 Token' }), { key: 'Enter' })
  expect(screen.queryByRole('checkbox', { name: /取消授權/ })).toBeNull()
  const input = screen.getByLabelText(/存取 Token.*選填/) as HTMLInputElement
  expect(input.disabled).toBe(false)

  const token = 'fixture-replacement-token'
  fireEvent.change(input, { target: { value: token } })
  fireEvent.click(screen.getByRole('button', { name: '儲存' }))

  await waitFor(() => expect(onSaved).toHaveBeenCalledOnce())
  expect(fetch).toHaveBeenCalledExactlyOnceWith(
    `/api/admin/servers/${authorizedServer.id}`,
    expect.objectContaining({
      method: 'PATCH',
      body: JSON.stringify({ clientId: '', token }),
    }),
  )
})

it('disables the token input while removing the stored pasted token', () => {
  render(
    <ServerDialog
      open
      server={{ ...authorizedServer, clientId: '', hasClientSecret: false }}
      onClose={vi.fn()}
      onSaved={vi.fn()}
    />,
  )
  const input = screen.getByLabelText(/存取 Token.*選填/) as HTMLInputElement
  expect(input.disabled).toBe(false)
  fireEvent.click(screen.getByRole('checkbox', { name: '移除已儲存的 Token' }))
  expect(input.disabled).toBe(true)
})
