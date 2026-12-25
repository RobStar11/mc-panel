import { apiGet } from './client'

export type PanelHealthStatus = 'ok' | 'degraded' | 'unhealthy'
export type ComponentStatus = 'ok' | 'unavailable' | 'error'

export interface ComponentHealth {
  status: ComponentStatus
  engine?: string
}

export interface HealthResponse {
  status: PanelHealthStatus
  components: {
    database: ComponentHealth
    docker: ComponentHealth
  }
}

export function getHealth(): Promise<HealthResponse> {
  return apiGet<HealthResponse>('/api/v1/health', { allowStatus: [503] })
}
