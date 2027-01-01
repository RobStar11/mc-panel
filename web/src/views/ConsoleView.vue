<script setup lang="ts">
import { storeToRefs } from 'pinia'
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError } from '../api/client'
import {
  sendConsoleCommand,
  serverLogsUrl,
  type ServerLogLine,
} from '../api/servers'
import { useAuthStore } from '../stores/auth'
import { useDashboardStore } from '../stores/dashboard'

const MAX_LINES = 1000
const RECONNECT_DELAY_MS = 3000
const MAX_SEARCH_LENGTH = 200
const MAX_COMMAND_LENGTH = 1024

type ConnectionState = 'connecting' | 'live' | 'reconnecting'

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const dashboardStore = useDashboardStore()
const { snapshot } = storeToRefs(dashboardStore)

const serverId = computed(() => {
  const raw = route.params.id
  const value = Array.isArray(raw) ? raw[0] : raw
  if (value === undefined || value === '') return null
  const parsed = Number(value)
  return Number.isInteger(parsed) && parsed > 0 ? parsed : null
})

const server = computed(
  () => snapshot.value?.servers.find((candidate) => candidate.id === serverId.value) ?? null,
)
const serverRunning = computed(() => server.value?.state === 'running')
const serverStateLabel = computed(() => {
  const state = server.value?.state ?? 'unknown'
  const key = `dashboard.serverStates.${state}`
  return te(key) ? t(key) : state
})

const lines = ref<ServerLogLine[]>([])
const connectionState = ref<ConnectionState>('connecting')
const searchInput = ref('')
const activeSearch = ref('')
const logContainer = ref<HTMLElement | null>(null)
const connectionLabel = computed(() => t(`console.connection.${connectionState.value}`))

const command = ref('')
const sending = ref(false)
const commandError = ref<string | null>(null)
const trimmedCommand = computed(() => command.value.trim())
const canSend = computed(
  () =>
    serverRunning.value &&
    !sending.value &&
    trimmedCommand.value !== '' &&
    [...trimmedCommand.value].length <= MAX_COMMAND_LENGTH,
)
const commandErrorMessage = computed(() => {
  if (!commandError.value) return ''
  const key = `servers.errors.${commandError.value}`
  return te(key) ? t(key) : t('servers.errors.unknown')
})
const commandHint = computed(() => {
  if (!server.value) return t('console.serverUnknown')
  if (!serverRunning.value) return t('console.serverNotRunning')
  return t('console.commandHint')
})

let source: EventSource | null = null
let reconnectTimer: ReturnType<typeof setTimeout> | null = null
let started = false

function parseLogLine(raw: string): ServerLogLine | null {
  let value: unknown
  try {
    value = JSON.parse(raw)
  } catch {
    return null
  }
  if (typeof value !== 'object' || value === null) return null
  const event = value as { type?: unknown; data?: unknown }
  if (event.type !== 'log' || typeof event.data !== 'object' || event.data === null) return null
  const data = event.data as { stream?: unknown; line?: unknown }
  if (typeof data.stream !== 'string' || typeof data.line !== 'string') return null
  return { stream: data.stream, line: data.line }
}

function scrollToBottom(): void {
  void nextTick(() => {
    const container = logContainer.value
    if (container) container.scrollTop = container.scrollHeight
  })
}

function scheduleReconnect(): void {
  if (!started || reconnectTimer !== null) return
  connectionState.value = 'reconnecting'
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null
    connect()
  }, RECONNECT_DELAY_MS)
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
}

function connect(): void {
  if (!started || serverId.value === null || source) return
  const eventSource = new EventSource(serverLogsUrl(serverId.value, activeSearch.value))
  source = eventSource
  eventSource.onopen = () => {
    if (source === eventSource) connectionState.value = 'live'
  }
  eventSource.onmessage = (message) => {
    if (source !== eventSource) return
    const entry = parseLogLine(message.data)
    if (!entry) return
    lines.value.push(entry)
    if (lines.value.length > MAX_LINES) {
      lines.value.splice(0, lines.value.length - MAX_LINES)
    }
    scrollToBottom()
  }
  eventSource.onerror = () => {
    if (source !== eventSource) return
    eventSource.close()
    source = null
    scheduleReconnect()
  }
}

function retryStream(): void {
  if (serverId.value === null) return
  closeStream()
  connectionState.value = 'reconnecting'
  connect()
}

function applyFilter(): void {
  if (serverId.value === null) return
  activeSearch.value = searchInput.value.trim().slice(0, MAX_SEARCH_LENGTH)
  lines.value = []
  closeStream()
  connectionState.value = 'connecting'
  connect()
}

async function sendCommand(): Promise<void> {
  if (!canSend.value || serverId.value === null) return
  commandError.value = null
  sending.value = true
  try {
    await sendConsoleCommand(serverId.value, trimmedCommand.value, auth.csrfToken)
    command.value = ''
  } catch (error) {
    commandError.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    sending.value = false
  }
}

function backToDashboard(): void {
  void router.push({ name: 'overview' })
}

onMounted(() => {
  if (serverId.value === null) return
  started = true
  void dashboardStore.start()
  connect()
})

onUnmounted(() => {
  started = false
  closeStream()
  dashboardStore.stop()
})
</script>

<template>
  <section class="console-page">
    <header class="page-header">
      <div>
        <h1>{{ t('console.title') }}</h1>
        <p v-if="server" class="muted" data-server-state>
          {{ server.name }} — {{ serverStateLabel }}
        </p>
      </div>
      <v-btn variant="tonal" prepend-icon="mdi-arrow-left" @click="backToDashboard">{{ t('console.back') }}</v-btn>
    </header>

    <p v-if="serverId === null" class="error" role="alert">
      {{ t('servers.errors.not_found') }}
    </p>

    <template v-else>
      <v-card class="console-card">
        <v-card-title class="console-card-title">
          <span>{{ t('console.logsTitle') }}</span>
          <span class="muted" data-connection-state>{{ connectionLabel }}</span>
        </v-card-title>
        <v-card-text>
          <form class="console-filter" @submit.prevent="applyFilter">
            <v-text-field
              v-model="searchInput"
              name="log_search"
              :label="t('console.filterLabel')"
              :hint="t('console.filterHint')"
              persistent-hint
              :maxlength="MAX_SEARCH_LENGTH"
              density="compact"
            />
            <v-btn type="submit" variant="tonal" data-apply-filter>
              {{ t('console.applyFilter') }}
            </v-btn>
            <v-btn variant="text" data-retry-logs @click="retryStream">
              {{ t('console.retry') }}
            </v-btn>
          </form>

          <div ref="logContainer" class="console-log" data-log-lines>
            <p v-if="lines.length === 0" class="muted">{{ t('console.noLogs') }}</p>
            <div
              v-for="(entry, index) in lines"
              :key="index"
              class="console-log-line"
              :data-stream="entry.stream"
            >
              <span class="console-stream">{{ entry.stream }}</span>
              <span>{{ entry.line }}</span>
            </div>
          </div>
        </v-card-text>
      </v-card>

      <v-card class="console-card">
        <v-card-title>{{ t('console.commandTitle') }}</v-card-title>
        <v-card-text>
          <form class="console-command" @submit.prevent="sendCommand">
            <v-text-field
              v-model="command"
              name="command"
              :label="t('console.commandLabel')"
              :hint="commandHint"
              persistent-hint
              autocomplete="off"
              density="comfortable"
              :disabled="!serverRunning || sending"
            />
            <v-btn
              type="submit"
              color="primary"
              :loading="sending"
              :disabled="!canSend"
              data-send-command
            >
              {{ sending ? t('console.sending') : t('console.send') }}
            </v-btn>
          </form>
          <p v-if="commandError" class="error" role="alert" data-command-error>
            {{ commandErrorMessage }}
          </p>
        </v-card-text>
      </v-card>
    </template>
  </section>
</template>
