import { defineStore } from 'pinia'
import { ref } from 'vue'
import {
  getDashboard,
  type DashboardEvent,
  type DashboardSnapshot,
  type ServerStatsDelta,
} from '../api/dashboard'

const STREAM_URL = '/api/v1/dashboard/stream'
const RECONNECT_DELAY_MS = 3000

function parseEvent(raw: string): DashboardEvent | null {
  let value: unknown
  try {
    value = JSON.parse(raw)
  } catch {
    return null
  }
  if (typeof value !== 'object' || value === null) return null
  const event = value as { type?: unknown; data?: unknown }
  if (typeof event.data !== 'object' || event.data === null) return null
  if (event.type === 'snapshot') {
    return { type: 'snapshot', data: event.data as DashboardSnapshot }
  }
  if (event.type === 'stats') {
    return { type: 'stats', data: event.data as ServerStatsDelta }
  }
  return null
}

export const useDashboardStore = defineStore('dashboard', () => {
  const snapshot = ref<DashboardSnapshot | null>(null)
  const loading = ref(false)
  const errorCode = ref<string | null>(null)
  const connected = ref(false)

  let source: EventSource | null = null
  let reconnectTimer: ReturnType<typeof setTimeout> | null = null
  let started = false

  function applyEvent(event: DashboardEvent): void {
    if (event.type === 'snapshot') {
      snapshot.value = event.data
      errorCode.value = null
      return
    }
    if (!snapshot.value) return
    const server = snapshot.value.servers.find((candidate) => candidate.id === event.data.serverId)
    if (!server) return
    server.cpuUsageCores = event.data.cpuUsageCores
    server.memoryUsageBytes = event.data.memoryUsageBytes
  }

  async function refresh(): Promise<void> {
    loading.value = true
    errorCode.value = null
    try {
      snapshot.value = await getDashboard()
    } catch (error) {
      errorCode.value = error instanceof Error ? error.message : 'unknown_error'
    } finally {
      loading.value = false
    }
  }

  function scheduleReconnect(): void {
    if (!started || reconnectTimer !== null) return
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      connect()
    }, RECONNECT_DELAY_MS)
  }

  function connect(): void {
    if (!started || source) return
    const eventSource = new EventSource(STREAM_URL)
    source = eventSource
    eventSource.onopen = () => {
      if (source === eventSource) connected.value = true
    }
    eventSource.onmessage = (message) => {
      if (source !== eventSource) return
      const event = parseEvent(message.data)
      if (event) applyEvent(event)
    }
    eventSource.onerror = () => {
      if (source !== eventSource) return
      connected.value = false
      eventSource.close()
      source = null
      scheduleReconnect()
    }
  }

  function closeStream(): void {
    if (reconnectTimer !== null) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
    if (source) {
      source.close()
      source = null
    }
    connected.value = false
  }

  async function start(): Promise<void> {
    if (started) return
    started = true
    await refresh()
    if (started) connect()
  }

  function stop(): void {
    started = false
    closeStream()
  }

  return { snapshot, loading, errorCode, connected, refresh, start, stop }
})
