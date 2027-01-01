<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError } from '../api/client'
import {
  listServerFiles,
  readServerTextFile,
  serverFileDownloadUrl,
  uploadServerFile,
  writeServerTextFile,
  type ServerFileEntry,
  type ServerFileListing,
  type ServerTextFile,
} from '../api/servers'
import { useAuthStore } from '../stores/auth'

const { t, te, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const serverId = computed(() => {
  const raw = route.params.id
  const value = Array.isArray(raw) ? raw[0] : raw
  if (value === undefined || value === '') return null
  const parsed = Number(value)
  return Number.isInteger(parsed) && parsed > 0 ? parsed : null
})

const currentPath = ref('')
const listing = ref<ServerFileListing | null>(null)
const loading = ref(true)
const loadError = ref<string | null>(null)
const actionError = ref<string | null>(null)
const selected = ref<ServerTextFile | null>(null)
const editorContent = ref('')
const openingPath = ref<string | null>(null)
const binaryPath = ref<string | null>(null)
const saving = ref(false)
const uploading = ref(false)

const isRoot = computed(() => currentPath.value === '')
const canSave = computed(
  () => selected.value !== null && !saving.value && editorContent.value !== selected.value.content,
)

const byteUnitKeys = [
  'dashboard.byteUnits.byte',
  'dashboard.byteUnits.kibibyte',
  'dashboard.byteUnits.mebibyte',
  'dashboard.byteUnits.gibibyte',
  'dashboard.byteUnits.tebibyte',
]

function formatBytes(value: number): string {
  let scaled = value
  let unit = 0
  while (scaled >= 1024 && unit < byteUnitKeys.length - 1) {
    scaled /= 1024
    unit += 1
  }
  const number = new Intl.NumberFormat(locale.value, { maximumFractionDigits: 1 }).format(scaled)
  return `${number} ${t(byteUnitKeys[unit])}`
}

function errorMessage(code: string | null): string {
  if (!code) return ''
  const key = `servers.errors.${code}`
  return te(key) ? t(key) : t('servers.errors.unknown')
}

const loadErrorMessage = computed(() => errorMessage(loadError.value))
const actionErrorMessage = computed(() => errorMessage(actionError.value))

async function load(): Promise<void> {
  if (serverId.value === null) return
  loading.value = true
  loadError.value = null
  try {
    listing.value = await listServerFiles(serverId.value, currentPath.value)
  } catch (error) {
    loadError.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    loading.value = false
  }
}

function clearSelection(): void {
  selected.value = null
  editorContent.value = ''
  binaryPath.value = null
  actionError.value = null
}

function openDir(entry: ServerFileEntry): void {
  currentPath.value = entry.path
  clearSelection()
  void load()
}

function goUp(): void {
  const index = currentPath.value.lastIndexOf('/')
  currentPath.value = index >= 0 ? currentPath.value.slice(0, index) : ''
  clearSelection()
  void load()
}

async function openFile(entry: ServerFileEntry): Promise<void> {
  if (serverId.value === null || entry.dir || entry.symlink) return
  actionError.value = null
  openingPath.value = entry.path
  try {
    const text = await readServerTextFile(serverId.value, entry.path)
    selected.value = text
    editorContent.value = text.content
    binaryPath.value = null
  } catch (error) {
    selected.value = null
    const code = error instanceof ApiError ? error.code : 'unknown'
    if (code === 'binary_file') {
      binaryPath.value = entry.path
    } else {
      actionError.value = code
    }
  } finally {
    openingPath.value = null
  }
}

async function saveFile(): Promise<void> {
  if (serverId.value === null || selected.value === null || !canSave.value) return
  saving.value = true
  actionError.value = null
  try {
    await writeServerTextFile(
      serverId.value,
      { path: selected.value.path, content: editorContent.value, sha256: selected.value.sha256 },
      auth.csrfToken,
    )
    const refreshed = await readServerTextFile(serverId.value, selected.value.path)
    selected.value = refreshed
    editorContent.value = refreshed.content
    await load()
  } catch (error) {
    actionError.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    saving.value = false
  }
}

async function onUpload(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file || serverId.value === null) return
  uploading.value = true
  actionError.value = null
  try {
    await uploadServerFile(serverId.value, currentPath.value, file, auth.csrfToken)
    await load()
  } catch (error) {
    actionError.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    uploading.value = false
    input.value = ''
  }
}

function backToDashboard(): void {
  void router.push({ name: 'overview' })
}

onMounted(() => {
  void load()
})
</script>

<template>
  <section class="files-page">
    <header class="page-header">
      <div>
        <h1>{{ t('files.title') }}</h1>
        <p class="muted">
          {{ t('files.currentFolder') }}: <code>{{ currentPath || '/' }}</code>
        </p>
      </div>
      <v-btn variant="tonal" prepend-icon="mdi-arrow-left" @click="backToDashboard">{{ t('files.back') }}</v-btn>
    </header>

    <p v-if="serverId === null" class="error" role="alert">
      {{ t('servers.errors.not_found') }}
    </p>
    <template v-else>
      <p v-if="loading" class="muted">{{ t('files.loading') }}</p>
      <p v-else-if="loadError" class="error" role="alert" data-load-error>
        {{ loadErrorMessage }}
      </p>
      <p v-if="actionError" class="error" role="alert" data-action-error>
        {{ actionErrorMessage }}
      </p>
      <p v-if="listing?.truncated" class="muted" data-truncated>
        {{ t('files.truncated') }}
      </p>

      <div class="files-toolbar">
        <v-btn variant="tonal" :disabled="isRoot || loading" data-action="up" @click="goUp">
          {{ t('files.up') }}
        </v-btn>
        <v-btn variant="text" :loading="loading" @click="load">
          {{ t('files.refresh') }}
        </v-btn>
        <span class="files-upload">
          <label for="server-file-upload">{{ t('files.upload') }}</label>
          <input
            id="server-file-upload"
            type="file"
            data-upload-input
            :disabled="uploading"
            @change="onUpload"
          />
          <span class="muted">{{ t('files.uploadHint') }}</span>
        </span>
      </div>

      <v-card class="files-card">
        <v-card-text>
          <p v-if="!loading && (listing?.entries.length ?? 0) === 0" class="muted">
            {{ t('files.empty') }}
          </p>
          <div v-for="entry in listing?.entries ?? []" :key="entry.path" class="files-row">
            <span class="files-name">{{ entry.name }}</span>
            <span v-if="entry.symlink" class="muted">{{ t('files.linkNotice') }}</span>
            <span v-else-if="!entry.dir" class="muted">{{ formatBytes(entry.size) }}</span>
            <v-btn
              v-if="entry.dir && !entry.symlink"
              size="small"
              variant="text"
              :data-open-dir="entry.path"
              @click="openDir(entry)"
            >
              {{ t('files.open') }}
            </v-btn>
            <template v-if="!entry.dir && !entry.symlink">
              <v-btn
                size="small"
                variant="text"
                :loading="openingPath === entry.path"
                :disabled="openingPath !== null"
                data-action="open-file"
                :data-path="entry.path"
                @click="openFile(entry)"
              >
                {{ t('files.edit') }}
              </v-btn>
              <v-btn
                size="small"
                variant="text"
                :href="serverId !== null ? serverFileDownloadUrl(serverId, entry.path) : undefined"
                :download="entry.name"
                data-action="download"
                :data-path="entry.path"
              >
                {{ t('files.download') }}
              </v-btn>
            </template>
          </div>
        </v-card-text>
      </v-card>

      <v-card v-if="binaryPath" class="files-card">
        <v-card-text>
          <p data-binary-notice>
            {{ t('files.binaryNotice') }} <code>{{ binaryPath }}</code>
          </p>
          <v-btn
            v-if="serverId !== null"
            variant="tonal"
            :href="serverFileDownloadUrl(serverId, binaryPath)"
            :download="binaryPath.split('/').pop()"
            data-action="download-binary"
          >
            {{ t('files.download') }}
          </v-btn>
        </v-card-text>
      </v-card>

      <v-card v-if="selected" class="files-card">
        <v-card-title>{{ selected.path }}</v-card-title>
        <v-card-text>
          <p class="muted">{{ t('files.editorHint') }}</p>
          <div data-editor>
            <v-textarea v-model="editorContent" rows="12" />
          </div>
          <v-btn
            color="primary"
            :loading="saving"
            :disabled="!canSave"
            data-action="save-file"
            @click="saveFile"
          >
            {{ saving ? t('files.saving') : t('files.save') }}
          </v-btn>
        </v-card-text>
      </v-card>
    </template>
  </section>
</template>

<style scoped>
.files-card {
  margin-bottom: 16px;
}

.files-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
}

.files-upload {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.files-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
}

.files-name {
  flex: 1;
  overflow-wrap: anywhere;
}
</style>
