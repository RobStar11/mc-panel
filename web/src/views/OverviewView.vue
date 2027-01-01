<script setup lang="ts">
import { storeToRefs } from 'pinia'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { ApiError } from '../api/client'
import type { DashboardServer } from '../api/dashboard'
import {
  deleteServer as deleteServerRequest,
  isTerminalOperation,
  restartServer as restartServerRequest,
  startServer as startServerRequest,
  stopServer as stopServerRequest,
  type Operation,
} from '../api/servers'
import OperationDialog from '../components/OperationDialog.vue'
import { useOperationTracker } from '../composables/useOperationTracker'
import { useAuthStore } from '../stores/auth'
import { useDashboardStore } from '../stores/dashboard'

const { t, te, locale } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const dashboardStore = useDashboardStore()
const { snapshot, loading, errorCode, connected } = storeToRefs(dashboardStore)
const { operation, pollError, track, reset } = useOperationTracker()

const actionError = ref<string | null>(null)
const deleteDialog = ref(false)
const deleteTarget = ref<DashboardServer | null>(null)
const deleteConfirm = ref('')
const deleteVolume = ref(true)
const deleteError = ref<string | null>(null)

const operationActive = computed(() => operation.value !== null)
const canConfirmDelete = computed(
  () => deleteTarget.value !== null && deleteConfirm.value === deleteTarget.value.name,
)
const actionErrorMessage = computed(() => serverErrorMessage(actionError.value))
const deleteErrorMessage = computed(() => serverErrorMessage(deleteError.value))

const byteUnitKeys = [
  'dashboard.byteUnits.byte',
  'dashboard.byteUnits.kibibyte',
  'dashboard.byteUnits.mebibyte',
  'dashboard.byteUnits.gibibyte',
  'dashboard.byteUnits.tebibyte',
]

function serverErrorMessage(code: string | null): string {
  if (!code) return ''
  const key = `servers.errors.${code}`
  return te(key) ? t(key) : t('servers.errors.unknown')
}

function errorCodeOf(error: unknown): string {
  return error instanceof ApiError ? error.code : 'unknown'
}

function formatNumber(value: number, maximumFractionDigits = 1): string {
  return new Intl.NumberFormat(locale.value, { maximumFractionDigits }).format(value)
}

function formatBytes(value: number | null): string {
  if (value === null) return t('dashboard.notAvailable')
  let scaled = value
  let unit = 0
  while (scaled >= 1024 && unit < byteUnitKeys.length - 1) {
    scaled /= 1024
    unit += 1
  }
  return `${formatNumber(scaled)} ${t(byteUnitKeys[unit])}`
}

function formatPercent(value: number | null): string {
  if (value === null) return t('dashboard.notAvailable')
  return new Intl.NumberFormat(locale.value, {
    style: 'percent',
    maximumFractionDigits: 1,
  }).format(value / 100)
}

function formatCores(value: number | null): string {
  if (value === null) return t('dashboard.notAvailable')
  return formatNumber(value, 2)
}

function formatBytesPair(used: number | null, total: number | null): string {
  if (used === null && total === null) return t('dashboard.notAvailable')
  return `${formatBytes(used)} / ${formatBytes(total)}`
}

function serverStateLabel(state: string): string {
  const key = `dashboard.serverStates.${state}`
  return te(key) ? t(key) : state
}

function serverStateColor(state: string): 'success' | 'warning' | 'error' | 'default' {
  if (state === 'running') return 'success'
  if (state === 'missing' || state === 'unknown' || state === 'dead') return 'error'
  if (state === 'paused' || state === 'restarting' || state === 'removing') return 'warning'
  return 'default'
}

function serverCPU(server: DashboardServer): string {
  const usage = formatCores(server.cpuUsageCores)
  if (server.cpuLimitCores === null) {
    return t('dashboard.usageNoLimit', { usage })
  }
  const limit = formatCores(server.cpuLimitCores)
  if (server.cpuUsageCores !== null && server.cpuLimitCores > 0) {
    const percent = formatPercent((server.cpuUsageCores / server.cpuLimitCores) * 100)
    return t('dashboard.usageOfLimitPercent', { usage, limit, percent })
  }
  return t('dashboard.usageOfLimit', { usage, limit })
}

function serverMemory(server: DashboardServer): string {
  const usage = formatBytes(server.memoryUsageBytes)
  if (server.memoryLimitBytes === null) {
    return t('dashboard.usageNoLimit', { usage })
  }
  return t('dashboard.usageOfLimit', { usage, limit: formatBytes(server.memoryLimitBytes) })
}

function serverStorage(server: DashboardServer): string {
  const usage = formatBytes(server.storageUsageBytes)
  if (server.storageLimitBytes === null) {
    return t('dashboard.usageNoLimit', { usage })
  }
  return t('dashboard.usageOfLimit', {
    usage,
    limit: formatBytes(server.storageLimitBytes),
  })
}

async function refreshAfterOperation(): Promise<void> {
  const current = operation.value
  if (!current || isTerminalOperation(current) || pollError.value) {
    await dashboardStore.refresh()
  }
}

async function runOperation(request: () => Promise<Operation>): Promise<void> {
  actionError.value = null
  try {
    const initial = await request()
    await track(initial)
    await refreshAfterOperation()
  } catch (error) {
    actionError.value = errorCodeOf(error)
  }
}

function startAction(id: number): void {
  void runOperation(() => startServerRequest(id, auth.csrfToken))
}

function stopAction(id: number): void {
  void runOperation(() => stopServerRequest(id, auth.csrfToken))
}

function restartAction(id: number): void {
  void runOperation(() => restartServerRequest(id, auth.csrfToken))
}

function editServer(id: number): void {
  void router.push({ name: 'server-edit', params: { id } })
}

function openConsole(id: number): void {
  void router.push({ name: 'server-console', params: { id } })
}

function openPlayers(id: number): void {
  void router.push({ name: 'server-players', params: { id } })
}

function openFiles(id: number): void {
  void router.push({ name: 'server-files', params: { id } })
}

function createServer(): void {
  void router.push({ name: 'server-create' })
}

function openDelete(server: DashboardServer): void {
  deleteTarget.value = server
  deleteConfirm.value = ''
  deleteVolume.value = true
  deleteError.value = null
  deleteDialog.value = true
}

async function confirmDelete(): Promise<void> {
  if (!deleteTarget.value || !canConfirmDelete.value) return
  deleteError.value = null
  const target = deleteTarget.value
  try {
    const initial = await deleteServerRequest(
      target.id,
      deleteVolume.value,
      deleteConfirm.value,
      auth.csrfToken,
    )
    deleteDialog.value = false
    await track(initial)
    await refreshAfterOperation()
  } catch (error) {
    deleteError.value = errorCodeOf(error)
  }
}

function closeOperation(): void {
  reset()
}

onMounted(() => {
  void dashboardStore.start()
})

onUnmounted(() => {
  reset()
  dashboardStore.stop()
})
</script>

<template>
  <section class="dashboard-page">
    <header class="page-header">
      <h1>{{ t('dashboard.title') }}</h1>
      <div class="page-actions">
        <v-chip
          v-if="snapshot"
          :color="connected ? 'success' : 'warning'"
          variant="tonal"
          size="small"
          label
        >
          {{ connected ? t('dashboard.live') : t('dashboard.reconnecting') }}
        </v-chip>
        <v-btn color="primary" data-create-server @click="createServer">
          {{ t('dashboard.createServer') }}
        </v-btn>
        <v-btn
          color="primary"
          variant="tonal"
          :loading="loading"
          @click="dashboardStore.refresh()"
        >
          {{ t('dashboard.refresh') }}
        </v-btn>
      </div>
    </header>

    <p v-if="loading && !snapshot" class="muted" role="status">
      {{ t('dashboard.loading') }}
    </p>
    <p v-else-if="errorCode && !snapshot" class="error" role="alert">
      {{ t('dashboard.error') }}
    </p>

    <template v-if="snapshot">
      <v-alert
        v-if="!snapshot.docker.available"
        type="warning"
        variant="tonal"
        density="compact"
        class="dashboard-alert"
      >
        {{ t('dashboard.dockerUnavailable') }}
      </v-alert>

      <p v-if="errorCode" class="error" role="alert">
        {{ t('dashboard.error') }}
      </p>
      <p v-if="actionError" class="error" role="alert" data-action-error>
        {{ actionErrorMessage }}
      </p>

      <div class="status-grid">
        <v-card>
          <v-card-title class="card-title">
            {{ t('dashboard.hostTitle') }}
          </v-card-title>
          <v-card-text>
            <dl class="metric-list">
              <div class="metric-row">
                <dt>{{ t('dashboard.cpuUsage') }}</dt>
                <dd>{{ formatPercent(snapshot.host.cpuUsagePercent) }}</dd>
              </div>
              <div class="metric-row">
                <dt>{{ t('dashboard.cpuCores') }}</dt>
                <dd>{{ formatCores(snapshot.host.cpuCores) }}</dd>
              </div>
              <div class="metric-row">
                <dt>{{ t('dashboard.memory') }}</dt>
                <dd>
                  {{ formatBytesPair(snapshot.host.memoryUsedBytes, snapshot.host.memoryTotalBytes) }}
                </dd>
              </div>
              <div class="metric-row">
                <dt>{{ t('dashboard.disk') }}</dt>
                <dd>{{ formatBytesPair(snapshot.host.diskUsedBytes, snapshot.host.diskTotalBytes) }}</dd>
              </div>
            </dl>
          </v-card-text>
        </v-card>

        <v-card>
          <v-card-title class="card-title">
            {{ t('dashboard.capacityTitle') }}
          </v-card-title>
          <v-card-text>
            <dl class="metric-list">
              <div class="metric-row">
                <dt>{{ t('dashboard.capacityCpuAvailable') }}</dt>
                <dd>{{ formatCores(snapshot.capacity.cpuAvailableCores) }}</dd>
              </div>
              <div class="metric-row">
                <dt>{{ t('dashboard.capacityCpuReserved') }}</dt>
                <dd>{{ formatCores(snapshot.capacity.cpuReservedCores) }}</dd>
              </div>
              <div class="metric-row">
                <dt>{{ t('dashboard.capacityMemoryAvailable') }}</dt>
                <dd>{{ formatBytes(snapshot.capacity.memoryAvailableBytes) }}</dd>
              </div>
              <div class="metric-row">
                <dt>{{ t('dashboard.capacityMemoryReserved') }}</dt>
                <dd>{{ formatBytes(snapshot.capacity.memoryReservedBytes) }}</dd>
              </div>
              <div class="metric-row">
                <dt>{{ t('dashboard.capacityMargin') }}</dt>
                <dd>
                  {{
                    t('dashboard.capacityMarginValue', {
                      percent: formatPercent(snapshot.capacity.marginPercent),
                    })
                  }}
                </dd>
              </div>
            </dl>
          </v-card-text>
        </v-card>
      </div>

      <section class="dashboard-section">
        <h2 class="section-title">{{ t('dashboard.serversTitle') }}</h2>
        <p v-if="snapshot.servers.length === 0" class="muted">
          {{ t('dashboard.noServers') }}
        </p>
        <div v-else class="status-grid">
          <v-card
            v-for="server in snapshot.servers"
            :key="server.id"
            :data-server-id="server.id"
          >
            <v-card-title class="card-title">
              <span>{{ server.name }}</span>
              <v-chip
                :color="serverStateColor(server.state)"
                variant="tonal"
                size="small"
                label
              >
                {{ serverStateLabel(server.state) }}
              </v-chip>
            </v-card-title>
            <v-card-text>
              <dl class="metric-list">
                <div class="metric-row">
                  <dt>{{ t('dashboard.cpu') }}</dt>
                  <dd>{{ serverCPU(server) }}</dd>
                </div>
                <div class="metric-row">
                  <dt>{{ t('dashboard.memory') }}</dt>
                  <dd>{{ serverMemory(server) }}</dd>
                </div>
                <div class="metric-row">
                  <dt>{{ t('dashboard.storage') }}</dt>
                  <dd>{{ serverStorage(server) }}</dd>
                </div>
              </dl>
              <v-alert
                v-if="server.storageExceeded"
                type="warning"
                variant="tonal"
                density="compact"
                class="dashboard-alert"
                data-storage-alert
              >
                {{ t('dashboard.storageExceeded') }}
              </v-alert>
              <div class="server-actions">
                <v-btn
                  v-if="server.state !== 'running'"
                  size="small"
                  :disabled="operationActive"
                  data-action="start"
                  @click="startAction(server.id)"
                >
                  {{ t('servers.actions.start') }}
                </v-btn>
                <v-btn
                  v-if="server.state === 'running'"
                  size="small"
                  :disabled="operationActive"
                  data-action="stop"
                  @click="stopAction(server.id)"
                >
                  {{ t('servers.actions.stop') }}
                </v-btn>
                <v-btn
                  v-if="server.state === 'running'"
                  size="small"
                  :disabled="operationActive"
                  data-action="restart"
                  @click="restartAction(server.id)"
                >
                  {{ t('servers.actions.restart') }}
                </v-btn>
                <v-btn
                  size="small"
                  variant="text"
                  data-action="console"
                  @click="openConsole(server.id)"
                >
                  {{ t('servers.actions.console') }}
                </v-btn>
                <v-btn
                  size="small"
                  variant="text"
                  data-action="players"
                  @click="openPlayers(server.id)"
                >
                  {{ t('servers.actions.players') }}
                </v-btn>
                <v-btn
                  size="small"
                  variant="text"
                  data-action="files"
                  @click="openFiles(server.id)"
                >
                  {{ t('servers.actions.files') }}
                </v-btn>
                <v-btn
                  size="small"
                  variant="text"
                  :disabled="operationActive"
                  data-action="edit"
                  @click="editServer(server.id)"
                >
                  {{ t('servers.actions.edit') }}
                </v-btn>
                <v-btn
                  size="small"
                  color="error"
                  variant="text"
                  :disabled="operationActive"
                  data-action="delete"
                  @click="openDelete(server)"
                >
                  {{ t('servers.actions.delete') }}
                </v-btn>
              </div>
            </v-card-text>
          </v-card>
        </div>
      </section>
    </template>

    <v-dialog v-model="deleteDialog" max-width="480">
      <v-card>
        <v-card-title>{{ t('servers.delete.title') }}</v-card-title>
        <v-card-text>
          <p class="muted">
            {{ t('servers.delete.description', { name: deleteTarget?.name ?? '' }) }}
          </p>
          <v-text-field
            v-model="deleteConfirm"
            name="delete_confirm"
            :label="t('servers.delete.confirmLabel')"
            density="comfortable"
            class="delete-confirm-field"
          />
          <v-checkbox
            v-model="deleteVolume"
            name="delete_volume"
            data-testid="delete-volume"
            :label="t('servers.delete.deleteVolume')"
            density="comfortable"
          />
          <p v-if="deleteError" class="error" role="alert">{{ deleteErrorMessage }}</p>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="deleteDialog = false">
            {{ t('servers.delete.cancel') }}
          </v-btn>
          <v-btn
            color="error"
            :disabled="!canConfirmDelete"
            data-confirm-delete
            @click="confirmDelete"
          >
            {{ t('servers.delete.confirm') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <OperationDialog
      :model-value="operation !== null"
      :operation="operation"
      :poll-error="pollError"
      @update:model-value="(open) => !open && closeOperation()"
    />
  </section>
</template>
