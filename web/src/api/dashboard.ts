import { apiGet } from './client'

export interface DockerState {
  available: boolean
}

export interface HostMetrics {
  cpuCores: number | null
  cpuUsagePercent: number | null
  memoryTotalBytes: number | null
  memoryUsedBytes: number | null
  diskTotalBytes: number | null
  diskUsedBytes: number | null
}

export interface Capacity {
  marginPercent: number
  cpuTotalCores: number | null
  cpuReservedCores: number | null
  cpuAvailableCores: number | null
  memoryTotalBytes: number | null
  memoryReservedBytes: number | null
  memoryAvailableBytes: number | null
}

export interface DashboardServer {
  id: number
  name: string
  containerId: string | null
  state: string
  cpuLimitCores: number | null
  memoryLimitBytes: number | null
  storageLimitBytes: number | null
  cpuUsageCores: number | null
  memoryUsageBytes: number | null
  storageUsageBytes: number | null
  storageExceeded: boolean
}

export interface DashboardSnapshot {
  docker: DockerState
  host: HostMetrics
  capacity: Capacity
  servers: DashboardServer[]
}

export interface ServerStatsDelta {
  serverId: number
  cpuUsageCores: number | null
  memoryUsageBytes: number | null
}

export type DashboardEvent =
  | { type: 'snapshot'; data: DashboardSnapshot }
  | { type: 'stats'; data: ServerStatsDelta }

export function getDashboard(): Promise<DashboardSnapshot> {
  return apiGet<DashboardSnapshot>('/api/v1/dashboard')
}
