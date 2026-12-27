import { apiGet, apiPost } from './client'

export interface AuthUser {
  id: number
  username: string
  role: string
}

export interface AuthSession {
  user: AuthUser
  csrf_token: string
}

export interface AuthStatus {
  setup_required: boolean
}

export function getAuthStatus(): Promise<AuthStatus> {
  return apiGet<AuthStatus>('/api/v1/auth/status')
}

export function getAuthSession(): Promise<AuthSession> {
  return apiGet<AuthSession>('/api/v1/auth/session')
}

export function setupAdmin(username: string, password: string): Promise<AuthSession> {
  return apiPost<AuthSession>('/api/v1/auth/setup', { username, password })
}

export function login(username: string, password: string): Promise<AuthSession> {
  return apiPost<AuthSession>('/api/v1/auth/login', { username, password })
}

export function logout(csrfToken: string): Promise<void> {
  return apiPost<void>('/api/v1/auth/logout', {}, { csrfToken })
}
