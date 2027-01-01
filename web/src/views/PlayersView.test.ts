import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ServerPlayers } from '../api/servers'
import i18n from '../locales'
import { createPanelVuetify } from '../plugins/vuetify'
import { useAuthStore } from '../stores/auth'
import PlayersView from './PlayersView.vue'

const pushMock = vi.hoisted(() => vi.fn())
const routeMock = vi.hoisted(() => ({ params: {} as Record<string, string> }))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
  useRoute: () => routeMock,
}))

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: vi.fn().mockResolvedValue(body),
  } as unknown as Response
}

interface FetchCall {
  url: string
  method: string
  body: string | null
  csrf: string | null
}

function installFetch(players: () => ServerPlayers, moderationStatus = 204, moderationCode = '') {
  const calls: FetchCall[] = []
  vi.mocked(fetch).mockImplementation(async (input, init) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    const headers = (init?.headers ?? {}) as Record<string, string>
    calls.push({ url, method, body: typeof init?.body === 'string' ? init.body : null, csrf: headers['X-CSRF-Token'] ?? null })
    if (url.startsWith('/api/v1/servers/1/players')) {
      return jsonResponse(players())
    }
    if (url.startsWith('/api/v1/servers/1/moderation')) {
      return moderationStatus === 204
        ? jsonResponse(null, 204)
        : jsonResponse({ error: moderationCode }, moderationStatus)
    }
    throw new Error(`unexpected fetch ${url}`)
  })
  return calls
}

function snapshot(): ServerPlayers {
  return {
    running: true,
    online: ['Steve', 'Alex'],
    whitelist: ['Steve'],
    ops: ['Steve'],
    bannedPlayers: ['Griefer'],
    bannedIps: ['203.0.113.7'],
  }
}

function mountView() {
  const pinia = createPinia()
  const auth = useAuthStore(pinia)
  auth.csrfToken = 'csrf-token'
  return mount(PlayersView, {
    global: {
      plugins: [pinia, createPanelVuetify(), i18n],
    },
  })
}

describe('PlayersView', () => {
  beforeEach(() => {
    routeMock.params = { id: '1' }
    pushMock.mockReset()
    vi.stubGlobal('fetch', vi.fn())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.clearAllMocks()
    document.body.innerHTML = ''
  })

  it('renders online players and all moderation lists', async () => {
    installFetch(snapshot)
    const wrapper = mountView()
    await flushPromises()

    const text = wrapper.text()
    for (const expected of ['Steve', 'Alex', 'Griefer', '203.0.113.7']) {
      expect(text).toContain(expected)
    }
    expect(wrapper.find('[data-player-action="kick"][data-target="Steve"]').exists()).toBe(true)
    expect(wrapper.find('[data-player-action="pardon"][data-target="Griefer"]').exists()).toBe(true)
    expect(wrapper.find('[data-player-action="pardon_ip"][data-target="203.0.113.7"]').exists()).toBe(true)
  })

  it('kicks an online player with CSRF and reloads the snapshot', async () => {
    const calls = installFetch(snapshot)
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-player-action="kick"][data-target="Steve"]').trigger('click')
    await flushPromises()

    const moderation = calls.find((call) => call.url.includes('/moderation'))
    expect(moderation?.method).toBe('POST')
    expect(moderation?.csrf).toBe('csrf-token')
    expect(JSON.parse(moderation?.body ?? '{}')).toEqual({ action: 'kick', target: 'Steve' })
    expect(calls.filter((call) => call.url.includes('/players')).length).toBeGreaterThanOrEqual(2)
  })

  it('bans a player with the reason from the form', async () => {
    const calls = installFetch(snapshot)
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('input[name="player_name"]').setValue('Griefer')
    await wrapper.find('input[name="ban_reason"]').setValue('griefing spawn')
    await wrapper.find('[data-action="ban"]').trigger('click')
    await flushPromises()

    const moderation = calls.find((call) => call.url.includes('/moderation'))
    expect(JSON.parse(moderation?.body ?? '{}')).toEqual({
      action: 'ban',
      target: 'Griefer',
      reason: 'griefing spawn',
    })
  })

  it('bans an IP from the IP form', async () => {
    const calls = installFetch(snapshot)
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('input[name="ip_address"]').setValue('198.51.100.23')
    await wrapper.find('[data-action="ban_ip"]').trigger('click')
    await flushPromises()

    const moderation = calls.find((call) => call.url.includes('/moderation'))
    expect(JSON.parse(moderation?.body ?? '{}')).toEqual({ action: 'ban_ip', target: '198.51.100.23' })
  })

  it('shows the localized error when moderation fails', async () => {
    installFetch(snapshot, 409, 'server_not_running')
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-player-action="kick"][data-target="Steve"]').trigger('click')
    await flushPromises()

    const alert = wrapper.find('[data-moderation-error]')
    expect(alert.exists()).toBe(true)
    expect(alert.text()).toContain('The server is not running.')
  })
})
