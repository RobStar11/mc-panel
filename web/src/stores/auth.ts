import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import {
  getAuthSession,
  getAuthStatus,
  login as loginRequest,
  logout as logoutRequest,
  setupAdmin as setupRequest,
  type AuthSession,
  type AuthUser,
} from '../api/auth'

export type AuthState = 'unknown' | 'authenticated' | 'unauthenticated'

export const useAuthStore = defineStore('auth', () => {
  const status = ref<AuthState>('unknown')
  const setupRequired = ref(false)
  const user = ref<AuthUser | null>(null)
  const csrfToken = ref<string | null>(null)
  const authenticated = computed(() => status.value === 'authenticated')

  let initialized = false
  let initializing: Promise<void> | null = null

  function applySession(session: AuthSession): void {
    status.value = 'authenticated'
    user.value = session.user
    csrfToken.value = session.csrf_token
    setupRequired.value = false
  }

  function clearSession(): void {
    status.value = 'unauthenticated'
    user.value = null
    csrfToken.value = null
  }

  async function loadInitialSession(): Promise<void> {
    try {
      applySession(await getAuthSession())
    } catch {
      clearSession()
      try {
        setupRequired.value = (await getAuthStatus()).setup_required
      } catch {
        setupRequired.value = false
      }
    }
  }

  async function initialize(): Promise<void> {
    if (initialized) return
    if (!initializing) {
      initializing = loadInitialSession().finally(() => {
        initialized = true
        initializing = null
      })
    }
    await initializing
  }

  async function login(username: string, password: string): Promise<void> {
    applySession(await loginRequest(username, password))
  }

  async function setup(username: string, password: string): Promise<void> {
    applySession(await setupRequest(username, password))
  }

  async function logout(): Promise<void> {
    try {
      if (csrfToken.value) {
        await logoutRequest(csrfToken.value)
      }
    } finally {
      clearSession()
      setupRequired.value = false
    }
  }

  return {
    status,
    setupRequired,
    user,
    csrfToken,
    authenticated,
    initialize,
    login,
    setup,
    logout,
  }
})
