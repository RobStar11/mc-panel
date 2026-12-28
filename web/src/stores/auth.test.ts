import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useAuthStore } from './auth'

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: vi.fn().mockResolvedValue(body),
  } as unknown as Response
}

describe('auth store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.stubGlobal('fetch', vi.fn())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('loads an existing session', async () => {
    vi.mocked(fetch).mockResolvedValue(
      jsonResponse({
        user: { id: 1, username: 'admin', role: 'admin' },
        csrf_token: 'csrf-token',
      }),
    )

    const auth = useAuthStore()
    await auth.initialize()

    expect(auth.authenticated).toBe(true)
    expect(auth.setupRequired).toBe(false)
    expect(auth.user?.username).toBe('admin')
    expect(auth.csrfToken).toBe('csrf-token')
    expect(fetch).toHaveBeenCalledWith('/api/v1/auth/session', {
      headers: { Accept: 'application/json' },
    })
  })

  it('reports setup required when there is no session', async () => {
    vi.mocked(fetch)
      .mockResolvedValueOnce(jsonResponse({ error: 'unauthenticated' }, 401))
      .mockResolvedValueOnce(jsonResponse({ setup_required: true }))

    const auth = useAuthStore()
    await auth.initialize()

    expect(auth.authenticated).toBe(false)
    expect(auth.setupRequired).toBe(true)
    expect(fetch).toHaveBeenNthCalledWith(2, '/api/v1/auth/status', {
      headers: { Accept: 'application/json' },
    })
  })

  it('logs in and logs out with the CSRF header', async () => {
    vi.mocked(fetch)
      .mockResolvedValueOnce(
        jsonResponse({
          user: { id: 1, username: 'admin', role: 'admin' },
          csrf_token: 'csrf-token',
        }),
      )
      .mockResolvedValueOnce({
        ok: true,
        status: 204,
        json: vi.fn(),
      } as unknown as Response)

    const auth = useAuthStore()
    await auth.login('admin', 'correct-horse-123')

    expect(auth.authenticated).toBe(true)
    expect(fetch).toHaveBeenNthCalledWith(1, '/api/v1/auth/login', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
      },
      body: JSON.stringify({ username: 'admin', password: 'correct-horse-123' }),
    })

    await auth.logout()

    expect(auth.authenticated).toBe(false)
    expect(auth.user).toBeNull()
    expect(auth.csrfToken).toBeNull()
    expect(fetch).toHaveBeenNthCalledWith(2, '/api/v1/auth/logout', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'csrf-token',
      },
      body: '{}',
    })
  })
})
