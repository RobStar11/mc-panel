import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { nextTick } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DashboardSnapshot } from '../api/dashboard'
import i18n from '../locales'
import { createPanelVuetify } from '../plugins/vuetify'
import { useAuthStore } from '../stores/auth'
import OverviewView from './OverviewView.vue'

const pushMock = vi.hoisted(() => vi.fn())

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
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
}

const VDialogStub = {
  props: ['modelValue'],
  template: '<div v-if="modelValue" class="v-dialog-stub"><slot /></div>',
}

function mountView(pinia = createPinia()) {
  return mount(OverviewView, {
    global: {
      plugins: [pinia, createPanelVuetify(), i18n],
      stubs: { VDialog: VDialogStub },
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
        storageLimitBytes: null,
        cpuUsageCores: 0.5,
        memoryUsageBytes: gib,
        storageUsageBytes: null,
        storageExceeded: false,
      },
      {
        id: 2,
        name: 'mc-panel-2',
        containerId: 'c2',
        state: 'running',
        cpuLimitCores: 4,
        memoryLimitBytes: 4 * gib,
        storageLimitBytes: null,
        cpuUsageCores: 0.5,
        memoryUsageBytes: gib,
        storageUsageBytes: null,
        storageExceeded: false,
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
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
    document.body.innerHTML = ''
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
        storageLimitBytes: null,
        cpuUsageCores: null,
        memoryUsageBytes: null,
        storageUsageBytes: null,
        storageExceeded: false,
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

  it('shows storage usage and exceeded alerts', async () => {
    const snapshot = makeSnapshot()
    snapshot.servers[0].storageLimitBytes = 2 * gib
    snapshot.servers[0].storageUsageBytes = 3 * gib
    snapshot.servers[0].storageExceeded = true
    snapshot.servers[1].storageLimitBytes = 4 * gib
    snapshot.servers[1].storageUsageBytes = gib
    vi.mocked(fetch).mockResolvedValue(jsonResponse(snapshot))

    const wrapper = mountView()
    await flushPromises()

    const exceeded = wrapper.find('[data-server-id="1"]')
    expect(exceeded.text()).toContain('3 GiB / 2 GiB')
    expect(exceeded.find('[data-storage-alert]').text()).toContain('Storage limit exceeded')
    const normal = wrapper.find('[data-server-id="2"]')
    expect(normal.text()).toContain('1 GiB / 4 GiB')
    expect(normal.find('[data-storage-alert]').exists()).toBe(false)
  })

  it('navigates to create and edit views', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse(makeSnapshot()))

    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-create-server]').trigger('click')
    expect(pushMock).toHaveBeenCalledWith({ name: 'server-create' })

    await wrapper.find('[data-server-id="1"] [data-action="edit"]').trigger('click')
    expect(pushMock).toHaveBeenCalledWith({ name: 'server-edit', params: { id: 1 } })

    await wrapper.find('[data-server-id="1"] [data-action="console"]').trigger('click')
    expect(pushMock).toHaveBeenCalledWith({ name: 'server-console', params: { id: 1 } })
  })

  it('runs lifecycle actions, polls operation progress, and refreshes the dashboard', async () => {
    vi.useFakeTimers()
    const initial = makeSnapshot()
    initial.servers[0].state = 'exited'
    const completed = makeSnapshot()
    vi.mocked(fetch)
      .mockResolvedValueOnce(jsonResponse(initial))
      .mockResolvedValueOnce(
        jsonResponse({ id: 5, type: 'start', serverId: 1, phase: 'queued' }, 202),
      )
      .mockResolvedValueOnce(
        jsonResponse({ id: 5, type: 'start', serverId: 1, phase: 'pulling_image' }),
      )
      .mockResolvedValueOnce(jsonResponse({ id: 5, type: 'start', serverId: 1, phase: 'done' }))
      .mockResolvedValueOnce(jsonResponse(completed))
    const pinia = createPinia()
    const auth = useAuthStore(pinia)
    auth.csrfToken = 'csrf-token'
    const wrapper = mountView(pinia)
    await flushPromises()

    const card = wrapper.find('[data-server-id="1"]')
    expect(card.find('[data-action="stop"]').exists()).toBe(false)
    await card.find('[data-action="start"]').trigger('click')
    await flushPromises()

    expect(fetch).toHaveBeenNthCalledWith(2, '/api/v1/servers/1/start', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'csrf-token',
      },
      body: '{}',
    })
    expect(wrapper.text()).toContain('Queued')

    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    expect(fetch).toHaveBeenNthCalledWith(3, '/api/v1/operations/5', {
      headers: { Accept: 'application/json' },
    })
    expect(wrapper.text()).toContain('Pulling image')

    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    expect(fetch).toHaveBeenNthCalledWith(4, '/api/v1/operations/5', {
      headers: { Accept: 'application/json' },
    })
    expect(wrapper.text()).toContain('Operation completed')
    expect(fetch).toHaveBeenNthCalledWith(5, '/api/v1/dashboard', {
      headers: { Accept: 'application/json' },
    })
  })

  it('requires the exact server name before deleting and defaults to deleting the volume', async () => {
    vi.useFakeTimers()
    vi.mocked(fetch)
      .mockResolvedValueOnce(jsonResponse(makeSnapshot()))
      .mockResolvedValueOnce(
        jsonResponse({ id: 6, type: 'delete', serverId: 1, phase: 'queued' }, 202),
      )
      .mockResolvedValueOnce(jsonResponse({ id: 6, type: 'delete', serverId: 1, phase: 'done' }))
      .mockResolvedValueOnce(jsonResponse(makeSnapshot()))
    const pinia = createPinia()
    const auth = useAuthStore(pinia)
    auth.csrfToken = 'csrf-token'
    const wrapper = mountView(pinia)
    await flushPromises()

    await wrapper.find('[data-server-id="1"] [data-action="delete"]').trigger('click')
    await flushPromises()
    const confirmButton = wrapper.find('[data-confirm-delete]')
    expect(confirmButton.attributes('disabled')).toBeDefined()

    const confirmInput = wrapper.find('input[name="delete_confirm"]')
    await confirmInput.setValue('mc-panel-')
    expect(confirmButton.attributes('disabled')).toBeDefined()

    await confirmInput.setValue('mc-panel-1')
    expect(confirmButton.attributes('disabled')).toBeUndefined()
    await confirmButton.trigger('click')
    await flushPromises()

    const deleteCall = vi.mocked(fetch).mock.calls[1]
    expect(deleteCall[0]).toBe(
      '/api/v1/servers/1?deleteVolume=true&confirm=mc-panel-1',
    )
    expect(deleteCall[1]).toMatchObject({
      method: 'DELETE',
      headers: {
        Accept: 'application/json',
        'X-CSRF-Token': 'csrf-token',
      },
    })

    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()
    expect(fetch).toHaveBeenNthCalledWith(4, '/api/v1/dashboard', {
      headers: { Accept: 'application/json' },
    })
  })
})
