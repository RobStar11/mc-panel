<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { isTerminalOperation, type Operation } from '../api/servers'

const props = defineProps<{
  modelValue: boolean
  operation: Operation | null
  pollError: string | null
}>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
}>()

const { t, te } = useI18n()

const terminal = computed(() => {
  if (props.pollError) return true
  return props.operation ? isTerminalOperation(props.operation) : false
})

const phaseLabel = computed(() => {
  if (!props.operation) return ''
  const key = `servers.operation.phases.${props.operation.phase}`
  return te(key) ? t(key) : props.operation.phase
})

const errorLabel = computed(() => {
  const code = props.pollError ?? props.operation?.error
  if (!code) return ''
  const key = `servers.errors.${code}`
  return te(key) ? t(key) : code
})

function close(): void {
  emit('update:modelValue', false)
}
</script>

<template>
  <v-dialog
    :model-value="modelValue"
    max-width="480"
    :persistent="!terminal"
    @update:model-value="emit('update:modelValue', $event)"
  >
    <v-card>
      <v-card-title>{{ t('servers.operation.title') }}</v-card-title>
      <v-card-text>
        <template v-if="operation">
          <p class="muted" data-operation-type>
            {{ t(`servers.operation.types.${operation.type}`) }}
          </p>
          <div class="operation-status" role="status" data-operation-phase>
            <v-progress-circular v-if="!terminal" indeterminate size="20" />
            <span>{{ phaseLabel }}</span>
          </div>
          <p v-if="operation.phase === 'failed' || pollError" class="error" role="alert">
            {{ t('servers.operation.failed') }}: {{ errorLabel }}
          </p>
          <p v-else-if="operation.phase === 'done'" data-operation-done>
            {{ t('servers.operation.completed') }}
          </p>
        </template>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn v-if="terminal" data-operation-close @click="close">
          {{ t('servers.operation.close') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
