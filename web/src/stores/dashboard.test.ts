import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { DashboardSnapshot } from '../api/dashboard'
import { useDashboardStore } from './dashboard'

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

  emitRaw(data: string): void {
    this.onmessage?.({ data } as MessageEvent)
  }

  emit(data: unknown): void {
    this.emitRaw(JSON.stringify(data))
  }

  fail(): void {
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

describe('dashboard store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    FakeEventSource.instances = []
    vi.stubGlobal('fetch', vi.fn())
    vi.stubGlobal('EventSource', FakeEventSource)
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('loads the initial snapshot and applies stream snapshots and stats deltas', async () => {
    vi.mocked(fetch).mockResolvedValue(jsonResponse(makeSnapshot()))
    const store = useDashboardStore()

    await store.start()

    expect(fetch).toHaveBeenCalledWith('/api/v1/dashboard', {
      headers: { Accept: 'application/json' },
    })
    expect(store.snapshot?.servers).toHaveLength(2)
    expect(FakeEventSource.instances).toHaveLength(1)
    const stream = FakeEventSource.instances[0]
    expect(stream.url).toBe('/api/v1/dashboard/stream')

    stream.open()
    expect(store.connected).toBe(true)

    stream.emit({
      type: 'stats',
      data: { serverId: 1, cpuUsageCores: 1.25, memoryUsageBytes: 2048 },
    })
    expect(store.snapshot?.servers[0].cpuUsageCores).toBe(1.25)
    expect(store.snapshot?.servers[0].memoryUsageBytes).toBe(2048)
    expect(store.snapshot?.servers[1].cpuUsageCores).toBe(0.5)

    stream.emit({
      type: 'stats',
      data: { serverId: 999, cpuUsageCores: 1, memoryUsageBytes: 1 },
    })
    expect(store.snapshot?.servers).toHaveLength(2)

    stream.emitRaw('not json')
    stream.emitRaw(JSON.stringify({ type: 'other', data: {} }))
    expect(store.snapshot?.servers).toHaveLength(2)

    const updated = makeSnapshot()
    updated.docker.available = false
    updated.servers = []
    stream.emit({ type: 'snapshot', data: updated })
    expect(store.snapshot?.docker.available).toBe(false)
    expect(store.snapshot?.servers).toEqual([])

    store.stop()
    expect(stream.closed).toBe(true)
  })

  it('reconnects after a stream error and stops cleanly', async () => {
    vi.useFakeTimers()
    vi.mocked(fetch).mockResolvedValue(jsonResponse(makeSnapshot()))
    const store = useDashboardStore()

    await store.start()

    expect(FakeEventSource.instances).toHaveLength(1)
    const first = FakeEventSource.instances[0]
    first.open()
    first.fail()

    expect(first.closed).toBe(true)
    expect(store.connected).toBe(false)
    expect(FakeEventSource.instances).toHaveLength(1)

    await vi.advanceTimersByTimeAsync(3000)

    expect(FakeEventSource.instances).toHaveLength(2)
    const second = FakeEventSource.instances[1]
    expect(second.url).toBe('/api/v1/dashboard/stream')

    store.stop()
    expect(second.closed).toBe(true)
    await vi.advanceTimersByTimeAsync(10000)
    expect(FakeEventSource.instances).toHaveLength(2)
  })

  it('keeps the last snapshot when a refresh fails', async () => {
    vi.mocked(fetch)
      .mockResolvedValueOnce(jsonResponse(makeSnapshot()))
      .mockRejectedValueOnce(new TypeError('network failure'))
    const store = useDashboardStore()

    await store.start()
    const initial = store.snapshot
    await store.refresh()

    expect(store.snapshot).toBe(initial)
    expect(store.errorCode).toBe('network_error')
    store.stop()
  })
})
