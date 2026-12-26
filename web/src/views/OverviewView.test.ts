import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import i18n from '../locales'
import { createPanelVuetify } from '../plugins/vuetify'
import OverviewView from './OverviewView.vue'

function mountView() {
  return mount(OverviewView, {
    global: {
      plugins: [createPinia(), createPanelVuetify(), i18n],
    },
  })
}

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: vi.fn().mockResolvedValue(body),
  } as unknown as Response
}

describe('OverviewView', () => {
  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('shows component health from the API', async () => {
    vi.mocked(fetch).mockResolvedValue(
      jsonResponse({
        status: 'ok',
        components: {
          database: { status: 'ok', engine: 'sqlite' },
          docker: { status: 'ok' },
        },
      }),
    )

    const wrapper = mountView()
    await flushPromises()

    expect(fetch).toHaveBeenCalledWith('/api/v1/health', {
      headers: { Accept: 'application/json' },
    })
    expect(wrapper.text()).toContain('System status')
    expect(wrapper.text()).toContain('Operational')
    expect(wrapper.text()).toContain('Database')
    expect(wrapper.text()).toContain('Engine: sqlite')
    expect(wrapper.text()).toContain('Docker Engine')
  })

  it('shows an error when the API is unreachable', async () => {
    vi.mocked(fetch).mockRejectedValue(new TypeError('network failure'))

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Could not reach the panel API.')
  })

  it('shows unhealthy details from a 503 health response', async () => {
    vi.mocked(fetch).mockResolvedValue(
      jsonResponse(
        {
          status: 'unhealthy',
          components: {
            database: { status: 'error', engine: 'postgres' },
            docker: { status: 'unavailable' },
          },
        },
        503,
      ),
    )

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Unhealthy')
    expect(wrapper.text()).toContain('Error')
    expect(wrapper.text()).toContain('Unavailable')
    expect(wrapper.text()).toContain('Engine: postgres')
  })

  it('shows a translated fallback when the engine is missing', async () => {
    vi.mocked(fetch).mockResolvedValue(
      jsonResponse({
        status: 'degraded',
        components: {
          database: { status: 'ok' },
          docker: { status: 'unavailable' },
        },
      }),
    )

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Degraded')
    expect(wrapper.text()).toContain('Engine: Unknown')
  })
})
