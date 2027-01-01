import { ApiError, apiDelete, apiGet, apiPost, apiPut } from './client'

export interface ServerPort {
  containerPort: number
  protocol: string
  hostPort: number
}

export interface Server {
  id: number
  name: string
  configured: boolean
  type: string
  version: string
  eulaAccepted: boolean
  ports: ServerPort[]
  cpuLimitCores: number | null
  memoryLimitBytes: number | null
  storageLimitBytes: number | null
  env: Record<string, string>
}

export interface ServerInput {
  name: string
  type: string
  version: string
  eulaAccepted: boolean
  ports: ServerPort[]
  cpuLimitCores: number | null
  memoryLimitBytes: number | null
  storageLimitBytes: number | null
  env: Record<string, string>
}

export interface ServerLogLine {
  stream: string
  line: string
}

export interface Operation {
  id: number
  type: string
  serverId: number
  phase: string
  error?: string
}

export const OPERATION_POLL_INTERVAL_MS = 500

export function listServers(): Promise<Server[]> {
  return apiGet<Server[]>('/api/v1/servers')
}

export function getServer(id: number): Promise<Server> {
  return apiGet<Server>(`/api/v1/servers/${id}`)
}

export function createServer(input: ServerInput, csrfToken: string | null): Promise<Operation> {
  return apiPost<Operation>('/api/v1/servers', input, { csrfToken })
}

export function updateServer(
  id: number,
  input: ServerInput,
  csrfToken: string | null,
): Promise<Server> {
  return apiPut<Server>(`/api/v1/servers/${id}`, input, { csrfToken })
}

export function deleteServer(
  id: number,
  deleteVolume: boolean,
  confirm: string,
  csrfToken: string | null,
): Promise<Operation> {
  const query = new URLSearchParams({
    deleteVolume: String(deleteVolume),
    confirm,
  })
  return apiDelete<Operation>(`/api/v1/servers/${id}?${query.toString()}`, { csrfToken })
}

export function startServer(id: number, csrfToken: string | null): Promise<Operation> {
  return apiPost<Operation>(`/api/v1/servers/${id}/start`, {}, { csrfToken })
}

export function stopServer(id: number, csrfToken: string | null): Promise<Operation> {
  return apiPost<Operation>(`/api/v1/servers/${id}/stop`, {}, { csrfToken })
}

export function restartServer(id: number, csrfToken: string | null): Promise<Operation> {
  return apiPost<Operation>(`/api/v1/servers/${id}/restart`, {}, { csrfToken })
}

export function serverLogsUrl(id: number, search = ''): string {
  const query = search === '' ? '' : `?${new URLSearchParams({ search }).toString()}`
  return `/api/v1/servers/${id}/logs/stream${query}`
}

export function sendConsoleCommand(
  id: number,
  command: string,
  csrfToken: string | null,
): Promise<void> {
  return apiPost<void>(`/api/v1/servers/${id}/console`, { command }, { csrfToken })
}

export interface ServerPlayers {
  running: boolean
  online: string[]
  whitelist: string[]
  ops: string[]
  bannedPlayers: string[]
  bannedIps: string[]
}

export interface ModerationInput {
  action: string
  target: string
  reason?: string
}

export function getServerPlayers(id: number): Promise<ServerPlayers> {
  return apiGet<ServerPlayers>(`/api/v1/servers/${id}/players`)
}

export function moderatePlayer(
  id: number,
  input: ModerationInput,
  csrfToken: string | null,
): Promise<void> {
  return apiPost<void>(`/api/v1/servers/${id}/moderation`, input, { csrfToken })
}

export interface ServerFileEntry {
  path: string
  name: string
  dir: boolean
  size: number
  symlink: boolean
}

export interface ServerFileListing {
  path: string
  entries: ServerFileEntry[]
  truncated: boolean
}

export interface ServerTextFile {
  path: string
  content: string
  sha256: string
  size: number
}

export function listServerFiles(id: number, path: string): Promise<ServerFileListing> {
  const query = new URLSearchParams({ path })
  return apiGet<ServerFileListing>(`/api/v1/servers/${id}/files?${query.toString()}`)
}

export function readServerTextFile(id: number, path: string): Promise<ServerTextFile> {
  const query = new URLSearchParams({ path })
  return apiGet<ServerTextFile>(`/api/v1/servers/${id}/files/content?${query.toString()}`)
}

export function writeServerTextFile(
  id: number,
  input: { path: string; content: string; sha256: string },
  csrfToken: string | null,
): Promise<void> {
  return apiPut<void>(`/api/v1/servers/${id}/files/content`, input, { csrfToken })
}

export function serverFileDownloadUrl(id: number, path: string): string {
  const query = new URLSearchParams({ path })
  return `/api/v1/servers/${id}/files/download?${query.toString()}`
}

export async function uploadServerFile(
  id: number,
  dirPath: string,
  file: File,
  csrfToken: string | null,
): Promise<void> {
  const form = new FormData()
  form.append('path', dirPath)
  form.append('file', file)
  const headers: Record<string, string> = {}
  if (csrfToken) {
    headers['X-CSRF-Token'] = csrfToken
  }
  let response: Response
  try {
    response = await fetch(`/api/v1/servers/${id}/files/upload`, { method: 'POST', headers, body: form })
  } catch {
    throw new ApiError(0, 'network_error')
  }
  if (!response.ok) {
    let code = 'http_error'
    try {
      const body = (await response.json()) as { error?: unknown }
      if (typeof body.error === 'string' && body.error !== '') {
        code = body.error
      }
    } catch {
      // Keep the generic code when the body is not JSON.
    }
    throw new ApiError(response.status, code)
  }
}

export function getOperation(id: number): Promise<Operation> {
  return apiGet<Operation>(`/api/v1/operations/${id}`)
}

export function isTerminalOperation(operation: Operation): boolean {
  return operation.phase === 'done' || operation.phase === 'failed'
}

export async function pollOperation(
  initial: Operation,
  onUpdate: (operation: Operation) => void,
  isCancelled: () => boolean,
): Promise<Operation | null> {
  let current = initial
  onUpdate(current)
  while (!isCancelled() && !isTerminalOperation(current)) {
    await new Promise((resolve) => setTimeout(resolve, OPERATION_POLL_INTERVAL_MS))
    if (isCancelled()) return null
    current = await getOperation(initial.id)
    onUpdate(current)
  }
  return isCancelled() ? null : current
}
