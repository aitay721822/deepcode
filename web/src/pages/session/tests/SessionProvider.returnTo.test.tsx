import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
  useSearch,
} from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { searchCodecs } from '../../../lib/searchCodecs'
import { queryParams } from '../../../lib/url'
import { LoginPage } from '../LoginPage'
import { SessionProvider } from '../SessionProvider'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('returns to the Wiki heading URL after signing in', async () => {
  const wikiUrl = '/repos/demo?page=2-server#h-request-routing'
  const user = { id: 'admin', username: 'admin', permissions: [] }
  let signedIn = false
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url === '/api/auth/signup') return Response.json({ open: false })
      if (url === '/api/auth/login') signedIn = true
      return signedIn ? Response.json(user) : new Response(null, { status: 401 })
    }),
  )
  const root = createRootRoute({
    component: () => (
      <SessionProvider>
        <Outlet />
      </SessionProvider>
    ),
  })
  const wikiRoute = createRoute({ getParentRoute: () => root, path: '/repos/demo', component: () => <h1>Wiki</h1> })
  const loginRoute = createRoute({
    getParentRoute: () => root,
    path: '/login',
    validateSearch: (search) => queryParams(search, 'next'),
    component: () => <LoginPage next={useSearch({ strict: false }).next} />,
  })
  const history = createMemoryHistory({ initialEntries: [wikiUrl] })
  const router = createRouter({ routeTree: root.addChildren([wikiRoute, loginRoute]), history, ...searchCodecs })
  render(<RouterProvider router={router} />)

  fireEvent.change(await screen.findByLabelText('使用者名稱'), { target: { value: 'admin' } })
  fireEvent.change(screen.getByLabelText('密碼'), { target: { value: 'password' } })
  fireEvent.click(screen.getByRole('button', { name: '登入' }))

  await screen.findByRole('heading', { name: 'Wiki' })
  expect(history.location.href).toBe(wikiUrl)
})
