<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError } from '../api/client'
import {
  createServer,
  getServer,
  updateServer,
  type ServerInput,
} from '../api/servers'
import OperationDialog from '../components/OperationDialog.vue'
import { useOperationTracker } from '../composables/useOperationTracker'
import { useAuthStore } from '../stores/auth'

interface EnvRow {
  key: string
  value: string
}

const serverTypes = ['VANILLA', 'PAPER', 'FABRIC', 'FORGE', 'NEOFORGE', 'QUILT']
// Presets for the version picker only; any typed version is accepted too.
const minecraftVersions = [
  'LATEST',
  '1.21.8',
  '1.21.7',
  '1.21.6',
  '1.21.5',
  '1.21.4',
  '1.21.3',
  '1.21.2',
  '1.21.1',
  '1.21',
  '1.20.6',
  '1.20.5',
  '1.20.4',
  '1.20.3',
  '1.20.2',
  '1.20.1',
  '1.20',
  '1.19.4',
  '1.19.3',
  '1.19.2',
  '1.18.2',
  '1.17.1',
  '1.16.5',
]
const MIB = 1024 * 1024
const GIB = 1024 * MIB

const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const { operation, pollError, track, reset } = useOperationTracker()

const serverId = computed(() => {
  const raw = route.params.id
  const value = Array.isArray(raw) ? raw[0] : raw
  if (value === undefined || value === '') return null
  const parsed = Number(value)
  return Number.isInteger(parsed) && parsed > 0 ? parsed : null
})
const isEdit = computed(() => serverId.value !== null)

const loading = ref(false)
const saving = ref(false)
const errorCode = ref<string | null>(null)

const name = ref('')
const serverType = ref('PAPER')
const version = ref('LATEST')
// v-combobox only commits free text on Enter; the search text is what the
// user actually typed or picked, so the form submits this value.
const versionSearch = ref('LATEST')
const eulaAccepted = ref(false)
const hostPort = ref('25565')
const cpuLimit = ref('')
const memoryLimit = ref('')
const memoryUnit = ref<'MiB' | 'GiB'>('MiB')
const storageLimit = ref('')
const envRows = ref<EnvRow[]>([])

const errorMessage = computed(() => {
  if (!errorCode.value) return ''
  const key = `servers.errors.${errorCode.value}`
  return te(key) ? t(key) : t('servers.errors.unknown')
})

function formatOptional(value: number | null): string {
  if (value === null) return ''
  return String(Number(value.toFixed(3)))
}

function parseFinite(raw: string): number | null | 'invalid' {
  const trimmed = raw.trim()
  if (trimmed === '') return null
  const value = Number(trimmed)
  return Number.isFinite(value) ? value : 'invalid'
}

function addEnvRow(): void {
  envRows.value.push({ key: '', value: '' })
}

function removeEnvRow(index: number): void {
  envRows.value.splice(index, 1)
}

function buildInput(): ServerInput | null {
  const cpu = parseFinite(cpuLimit.value)
  const memoryRaw = parseFinite(memoryLimit.value)
  const memoryMiB =
    memoryRaw === null || memoryRaw === 'invalid'
      ? memoryRaw
      : memoryUnit.value === 'GiB'
        ? memoryRaw * 1024
        : memoryRaw
  const storageGiB = parseFinite(storageLimit.value)
  if (cpu === 'invalid' || memoryMiB === 'invalid' || storageGiB === 'invalid') {
    errorCode.value = 'invalid_limits'
    return null
  }
  const port = Number(hostPort.value)
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    errorCode.value = 'invalid_ports'
    return null
  }
  const env: Record<string, string> = {}
  for (const row of envRows.value) {
    const key = row.key.trim()
    if (key === '') continue
    env[key] = row.value
  }
  return {
    name: name.value.trim(),
    type: serverType.value,
    version: versionSearch.value.trim(),
    eulaAccepted: true,
    ports: [{ containerPort: 25565, protocol: 'tcp', hostPort: port }],
    cpuLimitCores: cpu,
    memoryLimitBytes: memoryMiB === null ? null : Math.round(memoryMiB * MIB),
    storageLimitBytes: storageGiB === null ? null : Math.round(storageGiB * GIB),
    env,
  }
}

async function loadServer(): Promise<void> {
  if (serverId.value === null) return
  loading.value = true
  errorCode.value = null
  try {
    const server = await getServer(serverId.value)
    name.value = server.name
    serverType.value = server.type
    version.value = server.version
    versionSearch.value = server.version
    eulaAccepted.value = true
    const primary = server.ports.find(
      (port) => port.containerPort === 25565 && port.protocol === 'tcp',
    )
    hostPort.value = String(primary?.hostPort ?? 25565)
    cpuLimit.value = formatOptional(server.cpuLimitCores)
    memoryUnit.value = 'MiB'
    memoryLimit.value = formatOptional(
      server.memoryLimitBytes === null ? null : server.memoryLimitBytes / MIB,
    )
    storageLimit.value = formatOptional(
      server.storageLimitBytes === null ? null : server.storageLimitBytes / GIB,
    )
    envRows.value = Object.entries(server.env).map(([key, value]) => ({ key, value }))
  } catch (error) {
    errorCode.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    loading.value = false
  }
}

async function submit(): Promise<void> {
  errorCode.value = null
  if (!isEdit.value && !eulaAccepted.value) {
    errorCode.value = 'eula_required'
    return
  }
  const input = buildInput()
  if (!input) return

  saving.value = true
  try {
    if (isEdit.value) {
      await updateServer(serverId.value as number, input, auth.csrfToken)
      await router.push({ name: 'overview' })
      return
    }
    const initial = await createServer(input, auth.csrfToken)
    await track(initial)
  } catch (error) {
    errorCode.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    saving.value = false
  }
}

function closeOperation(): void {
  const phase = operation.value?.phase
  reset()
  if (phase === 'done') {
    void router.push({ name: 'overview' })
  }
}

function backToDashboard(): void {
  void router.push({ name: 'overview' })
}

onMounted(() => {
  void loadServer()
})

onUnmounted(() => {
  reset()
})
</script>

<template>
  <section class="server-form-page">
    <header class="page-header">
      <h1>{{ isEdit ? t('servers.editTitle') : t('servers.createTitle') }}</h1>
      <v-btn variant="tonal" prepend-icon="mdi-arrow-left" @click="backToDashboard">{{ t('servers.back') }}</v-btn>
    </header>

    <p v-if="loading" class="muted" role="status">{{ t('servers.loading') }}</p>

    <v-card v-else class="server-form-card">
      <v-card-text>
        <form class="server-form" @submit.prevent="submit">
          <v-text-field
            v-model="name"
            name="name"
            :label="t('servers.name')"
            density="comfortable"
          />
          <v-select
            v-model="serverType"
            name="type"
            data-testid="server-type"
            :items="serverTypes"
            :label="t('servers.type')"
            density="comfortable"
          />
          <v-combobox
            v-model="version"
            name="version"
            @update:search="versionSearch = $event ?? ''"
            :items="minecraftVersions"
            :label="t('servers.version')"
            :hint="t('servers.versionHint')"
            persistent-hint
            density="comfortable"
          />
          <v-text-field
            v-model="hostPort"
            name="host_port"
            type="number"
            min="1"
            max="65535"
            :label="t('servers.hostPort')"
            density="comfortable"
          />

          <p class="muted">{{ t('servers.limitsHint') }}</p>
          <v-text-field
            v-model="cpuLimit"
            name="cpu_limit"
            type="number"
            step="0.1"
            min="0"
            :label="t('servers.cpuLimit')"
            density="comfortable"
          />
          <div class="memory-row">
            <v-text-field
              v-model="memoryLimit"
              name="memory_limit"
              type="number"
              :min="memoryUnit === 'GiB' ? '0.5' : '512'"
              :label="t('servers.memoryLimit')"
              density="comfortable"
            />
            <v-btn-toggle
              v-model="memoryUnit"
              mandatory
              density="comfortable"
              variant="outlined"
              :aria-label="t('servers.memoryUnit')"
            >
              <v-btn value="MiB" data-memory-unit="MiB">{{ t('dashboard.byteUnits.mebibyte') }}</v-btn>
              <v-btn value="GiB" data-memory-unit="GiB">{{ t('dashboard.byteUnits.gibibyte') }}</v-btn>
            </v-btn-toggle>
          </div>
          <v-text-field
            v-model="storageLimit"
            name="storage_limit"
            type="number"
            min="0"
            :label="t('servers.storageLimit')"
            density="comfortable"
          />

          <v-checkbox
            v-if="!isEdit"
            v-model="eulaAccepted"
            name="eula"
            data-testid="eula"
            :label="t('servers.eula')"
            density="comfortable"
          />

          <section class="env-section">
            <h2 class="section-title">{{ t('servers.env') }}</h2>
            <p class="muted">{{ t('servers.envHint') }}</p>
            <div v-for="(row, index) in envRows" :key="index" class="env-row">
              <v-text-field
                v-model="row.key"
                name="env_key"
                :label="t('servers.envKey')"
                density="compact"
              />
              <v-text-field
                v-model="row.value"
                name="env_value"
                :label="t('servers.envValue')"
                density="compact"
              />
              <v-btn
                variant="text"
                color="error"
                data-remove-env
                @click="removeEnvRow(index)"
              >
                {{ t('servers.removeEnv') }}
              </v-btn>
            </div>
            <v-btn variant="tonal" size="small" data-add-env @click="addEnvRow">
              {{ t('servers.addEnv') }}
            </v-btn>
          </section>

          <p v-if="errorCode" class="error" role="alert">{{ errorMessage }}</p>

          <div class="form-actions">
            <v-btn variant="tonal" prepend-icon="mdi-arrow-left" @click="backToDashboard">{{ t('servers.back') }}</v-btn>
            <v-btn type="submit" color="primary" :loading="saving" :disabled="saving">
              {{ saving ? t('servers.saving') : isEdit ? t('servers.save') : t('servers.createButton') }}
            </v-btn>
          </div>
        </form>
      </v-card-text>
    </v-card>

    <OperationDialog
      :model-value="operation !== null"
      :operation="operation"
      :poll-error="pollError"
      @update:model-value="(open) => !open && closeOperation()"
    />
  </section>
</template>
