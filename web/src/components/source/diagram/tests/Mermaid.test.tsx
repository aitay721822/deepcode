import { cleanup, createEvent, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { Mermaid } from '../Mermaid'

vi.mock('mermaid', () => ({
  default: {
    initialize: vi.fn(),
    render: vi.fn(async () => ({ svg: '<svg></svg>' })),
  },
}))

afterEach(cleanup)

it.each(['img', 'group'])('zooms the fullscreen %s diagram on wheel', async (role) => {
  render(<Mermaid code="graph TD; source" onNode={role === 'group' ? vi.fn() : undefined} />)
  fireEvent.click(await screen.findByRole('button', { name: '全螢幕' }))
  const diagram = within(await screen.findByRole('dialog')).getByRole(role)
  expect(diagram.style.transform).toBe('translate(0px, 0px) scale(1)')

  const wheel = createEvent.wheel(diagram, { deltaY: -240 })
  fireEvent(diagram, wheel)

  expect(diagram.style.transform).toBe('translate(0px, 0px) scale(1.1)')
  expect(wheel.defaultPrevented).toBe(true)
})
