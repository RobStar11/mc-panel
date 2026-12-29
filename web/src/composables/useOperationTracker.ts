import { ref } from 'vue'
import { ApiError } from '../api/client'
import { pollOperation, type Operation } from '../api/servers'

export function useOperationTracker() {
  const operation = ref<Operation | null>(null)
  const pollError = ref<string | null>(null)
  let generation = 0

  async function track(initial: Operation): Promise<void> {
    const run = ++generation
    pollError.value = null
    operation.value = initial
    try {
      await pollOperation(
        initial,
        (next) => {
          if (run === generation) operation.value = next
        },
        () => run !== generation,
      )
    } catch (error) {
      if (run === generation) {
        pollError.value = error instanceof ApiError ? error.code : 'unknown'
      }
    }
  }

  function reset(): void {
    generation += 1
    operation.value = null
    pollError.value = null
  }

  return { operation, pollError, track, reset }
}
