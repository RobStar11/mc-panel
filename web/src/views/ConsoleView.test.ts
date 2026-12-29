import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { nextTick } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DashboardSnapshot } from '../api/dashboard'
import i18n from '../locales'
import { createPanelVuetify } from '../plugins/vuetify'
import { useAuthStore } from '../stores/auth'
import ConsoleView from './ConsoleView.vue'

const pushMock = vi.hoisted(() => vi.fn())
const routeMock = vi.hoisted(() => ({ params: {} as Record<string, string> }))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
  useRoute: () => routeMock,
}))

class FakeEventSource {
  static instances: FakeEventSource[] = []

  onopen: ((event: Event) => void) | null = null
  onmessage: ((event: MessageEvent) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  closed = false
  readonly url: string

  constructor(url: string) {
    this.url = url
    FakeEventSource.instances.push(this)
  }

  close(): void {
    this.closed = true
  }

  open(): void {
    this.onopen?.(new Event('open'))
  }

  emit(data: unknown): void {
    this.onmessage?.({ data: JSON.stringify(data) } as MessageEvent)
  }

  error(): void {
    this.onerror?.(new Event('error'))
  }
}

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: vi.fn().mockResolvedValue(body),
  } as unknown as Response
}

function makeSnapshot(state = 'running'): DashboardSnapshot {
  const gib = 1024 ** 3
  return {
    docker: { available: true },
    host: {
      cpuCores: 8,
      cpuUsagePercent: 25,
      memoryTotalBytes: 16 * gib,
      memoryUsedBytes: 4 * gib,
      diskTotalBytes: 100 * gib,
      diskUsedBytes: 20 * gib,
    },
    capacity: {
      marginPercent: 10,
      cpuTotalCores: 8,
      cpuReservedCores: 2,
      cpuAvailableCores: 5.2,
      memoryTotalBytes: 16 * gib,
      memoryReservedBytes: 4 * gib,
      memoryAvailableBytes: 10 * gib,
    },
    servers: [
      {
        id: 1,
        name: 'mc-panel-1',
        containerId: 'c1',
        state,
        cpuLimitCores: 2,
        memoryLimitBytes: 2 * gib,
        storageLimitBytes: null,
        cpuUsageCores: 0.5,
        memoryUsageBytes: gib,
        storageUsageBytes: null,
        storageExceeded: false,
      },
    ],
  }
}

function logsSources(): FakeEventSource[] {
  return FakeEventSource.instances.filter((source) => source.url.includes('/logs/stream'))
}

function latestLogsSource(): FakeEventSource {
  const sources = logsSources()
  const source = sources[sources.length - 1]
  if (!source) throw new Error('log stream was not created')
  return source
}

function mountView(snapshot = makeSnapshot()) {
  vi.mocked(fetch).mockResolvedValue(jsonResponse(snapshot))
  const pinia = createPinia()
  const auth = useAuthStore(pinia)
  auth.csrfToken = 'csrf-token'
  return mount(ConsoleView, {
    global: {
      plugins: [pinia, createPanelVuetify(), i18n],
    },
  })
}

describe('ConsoleView', () => {
  beforeEach(() => {
    routeMock.params = { id: '1' }
    pushMock.mockReset()
    FakeEventSource.instances = []
    vi.stubGlobal('fetch', vi.fn())
    vi.stubGlobal('EventSource', FakeEventSource)
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
    document.body.innerHTML = ''
  })

  it('streams logs, applies server-side filter, and caps local lines', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(fetch).toHaveBeenCalledWith('/api/v1/dashboard', {
      headers: { Accept: 'application/json' },
    })
    expect(latestLogsSource().url).toBe('/api/v1/servers/1/logs/stream')
    expect(wrapper.text()).toContain('Connecting...')
    expect(wrapper.find('[data-server-state]').text()).toContain('mc-panel-1 — Running')

    const first = latestLogsSource()
    first.open()
    await nextTick()
    expect(wrapper.find('[data-connection-state]').text()).toBe('Live')

    first.emit({ type: 'log', data: { stream: 'stdout', line: 'Starting server' } })
    first.emit({ type: 'log', data: { stream: 'stderr', line: 'Warning line' } })
    first.emit({ type: 'stats', data: { serverId: 1 } })
    first.emit({ type: 'log', data: { stream: 123, line: 'invalid' } })
    await nextTick()

    expect(wrapper.text()).toContain('Starting server')
    expect(wrapper.text()).toContain('Warning line')
    expect(wrapper.findAll('.console-log-line')).toHaveLength(2)
    expect(wrapper.find('.console-log-line[data-stream="stderr"]').text()).toContain('Warning line')

    for (let index = 0; index < 1005; index += 1) {
      first.emit({ type: 'log', data: { stream: 'stdout', line: `line-${index}` } })
    }
    await nextTick()
    const rendered = wrapper.findAll('.console-log-line')
    expect(rendered).toHaveLength(1000)
    expect(rendered[0].text()).toContain('line-5')
    expect(rendered[rendered.length - 1].text()).toContain('line-1004')
    expect(wrapper.text()).not.toContain('Starting server')

    await wrapper.find('input[name="log_search"]').setValue('error line')
    await wrapper.find('form.console-filter').trigger('submit')
    await flushPromises()

    expect(first.closed).toBe(true)
    expect(wrapper.findAll('.console-log-line')).toHaveLength(0)
    expect(wrapper.find('[data-connection-state]').text()).toBe('Connecting...')
    const filtered = latestLogsSource()
    expect(filtered).not.toBe(first)
    expect(new URL(filtered.url, 'http://localhost').pathname).toBe('/api/v1/servers/1/logs/stream')
    expect(new URL(filtered.url, 'http://localhost').searchParams.get('search')).toBe('error line')
  })

  it('reconnects after errors and on retry', async () => {
    vi.useFakeTimers()
    const wrapper = mountView()
    await flushPromises()

    const first = latestLogsSource()
    first.open()
    first.error()
    await nextTick()
    expect(wrapper.find('[data-connection-state]').text()).toBe('Reconnecting...')
    expect(first.closed).toBe(true)

    await vi.advanceTimersByTimeAsync(3000)
    const second = latestLogsSource()
    expect(second).not.toBe(first)
    second.open()
    await nextTick()
    expect(wrapper.find('[data-connection-state]').text()).toBe('Live')

    await wrapper.find('[data-retry-logs]').trigger('click')
    const third = latestLogsSource()
    expect(third).not.toBe(second)
    expect(second.closed).toBe(true)
  })

  it('sends trimmed commands with CSRF and reports API errors', async () => {
    const wrapper = mountView()
    await flushPromises()

    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse(undefined, 204))
    await wrapper.find('input[name="command"]').setValue('  say hello  ')
    await wrapper.find('form.console-command').trigger('submit')
    await flushPromises()

    expect(fetch).toHaveBeenNthCalledWith(2, '/api/v1/servers/1/console', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'csrf-token',
      },
      body: JSON.stringify({ command: 'say hello' }),
    })
    expect((wrapper.find('input[name="command"]').element as HTMLInputElement).value).toBe('')

    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ error: 'console_unavailable' }, 409))
    await wrapper.find('input[name="command"]').setValue('list')
    await wrapper.find('form.console-command').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[data-command-error]').text()).toContain(
      'The server console is unavailable',
    )
    expect((wrapper.find('input[name="command"]').element as HTMLInputElement).value).toBe('list')
  })

  it('disables command input when the server is not running', async () => {
    const wrapper = mountView(makeSnapshot('exited'))
    await flushPromises()

    expect(wrapper.text()).toContain('Start the server to send console commands.')
    expect(wrapper.find('input[name="command"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-send-command]').attributes('disabled')).toBeDefined()

    await wrapper.find('form.console-command').trigger('submit')
    await flushPromises()
    expect(fetch).toHaveBeenCalledTimes(1)
  })
})
