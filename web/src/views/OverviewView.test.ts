import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { nextTick } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DashboardSnapshot } from '../api/dashboard'
import i18n from '../locales'
import { createPanelVuetify } from '../plugins/vuetify'
import OverviewView from './OverviewView.vue'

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
}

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

const gib = 1024 ** 3

function makeSnapshot(): DashboardSnapshot {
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
        state: 'running',
        cpuLimitCores: 2,
        memoryLimitBytes: 2 * gib,
        cpuUsageCores: 0.5,
        memoryUsageBytes: gib,
      },
      {
        id: 2,
        name: 'mc-panel-2',
        containerId: 'c2',
        state: 'running',
        cpuLimitCores: 4,
        memoryLimitBytes: 4 * gib,
        cpuUsageCores: 0.5,
        memoryUsageBytes: gib,
      },
    ],
  }
}

describe('OverviewView', () => {
  beforeEach(() => {
    FakeEventSource.instances = []
    vi.stubGlobal('fetch', vi.fn())
    vi.stubGlobal('EventSource', FakeEventSource)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('shows host, capacity, and server metrics and updates only the changed server live', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse(makeSnapshot()))

    const wrapper = mountView()
    await flushPromises()

    expect(fetch).toHaveBeenCalledWith('/api/v1/dashboard', {
      headers: { Accept: 'application/json' },
    })
    expect(FakeEventSource.instances).toHaveLength(1)
    expect(FakeEventSource.instances[0].url).toBe('/api/v1/dashboard/stream')
    expect(wrapper.text()).toContain('Dashboard')
    expect(wrapper.text()).toContain('Host resources')
    expect(wrapper.text()).toContain('25%')
    expect(wrapper.text()).toContain('4 GiB / 16 GiB')
    expect(wrapper.text()).toContain('20 GiB / 100 GiB')
    expect(wrapper.text()).toContain('Capacity for new servers')
    expect(wrapper.text()).toContain('5.2')
    expect(wrapper.text()).toContain('10% of host total')
    expect(wrapper.text()).toContain('mc-panel-1')
    expect(wrapper.text()).toContain('Running')
    expect(wrapper.text()).toContain('0.5 / 2 (25% of limit)')
    expect(wrapper.text()).toContain('1 GiB / 2 GiB')
    expect(wrapper.text()).not.toContain('Docker Engine is unavailable')

    const stream = FakeEventSource.instances[0]
    stream.open()
    await nextTick()
    expect(wrapper.text()).toContain('Live')

    stream.emit({
      type: 'stats',
      data: { serverId: 2, cpuUsageCores: 1, memoryUsageBytes: 3 * gib },
    })
    await nextTick()

    const first = wrapper.find('[data-server-id="1"]').text()
    const second = wrapper.find('[data-server-id="2"]').text()
    expect(first).toContain('0.5 / 2 (25% of limit)')
    expect(first).toContain('1 GiB / 2 GiB')
    expect(second).toContain('1 / 4 (25% of limit)')
    expect(second).toContain('3 GiB / 4 GiB')
    expect(second).not.toContain('0.5 / 4')
  })

  it('warns when Docker is unavailable and shows missing metrics as N/D', async () => {
    const snapshot = makeSnapshot()
    snapshot.docker.available = false
    snapshot.host = {
      cpuCores: null,
      cpuUsagePercent: null,
      memoryTotalBytes: null,
      memoryUsedBytes: null,
      diskTotalBytes: null,
      diskUsedBytes: null,
    }
    snapshot.capacity = {
      marginPercent: 10,
      cpuTotalCores: null,
      cpuReservedCores: null,
      cpuAvailableCores: null,
      memoryTotalBytes: null,
      memoryReservedBytes: null,
      memoryAvailableBytes: null,
    }
    snapshot.servers = [
      {
        id: 1,
        name: 'mc-panel-1',
        containerId: null,
        state: 'unknown',
        cpuLimitCores: null,
        memoryLimitBytes: null,
        cpuUsageCores: null,
        memoryUsageBytes: null,
      },
    ]
    vi.mocked(fetch).mockResolvedValue(jsonResponse(snapshot))

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Docker Engine is unavailable. Server state and resource metrics are unavailable.')
    expect(wrapper.text()).toContain('Unknown')
    expect(wrapper.text()).toContain('N/D (No limit)')
    expect(wrapper.text()).toContain('10% of host total')
  })

  it('shows an error when the dashboard API is unreachable', async () => {
    vi.mocked(fetch).mockRejectedValue(new TypeError('network failure'))

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.text()).toContain('Could not load the dashboard.')
  })
})
