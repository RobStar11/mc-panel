import { defineStore } from 'pinia'
import { ref } from 'vue'
import { getHealth, type HealthResponse } from '../api/health'

export const useHealthStore = defineStore('health', () => {
  const health = ref<HealthResponse | null>(null)
  const loading = ref(false)
  const errorCode = ref<string | null>(null)

  async function refresh(): Promise<void> {
    loading.value = true
    errorCode.value = null
    try {
      health.value = await getHealth()
    } catch (error) {
      health.value = null
      errorCode.value = error instanceof Error ? error.message : 'unknown_error'
    } finally {
      loading.value = false
    }
  }

  return { health, loading, errorCode, refresh }
})
