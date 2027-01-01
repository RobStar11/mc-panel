<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ApiError } from '../api/client'
import {
  getServerPlayers,
  moderatePlayer,
  type ModerationInput,
  type ServerPlayers,
} from '../api/servers'
import { useAuthStore } from '../stores/auth'

const MAX_REASON_LENGTH = 200

interface SectionAction {
  action: string
  labelKey: string
}

interface Section {
  key: string
  titleKey: string
  items: string[]
  actions: SectionAction[]
}

const { t, te } = useI18n()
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

const players = ref<ServerPlayers | null>(null)
const loading = ref(true)
const loadError = ref<string | null>(null)
const actionError = ref<string | null>(null)
const busyKey = ref<string | null>(null)
const username = ref('')
const ipAddress = ref('')
const reason = ref('')

const stateLabel = computed(() =>
  players.value?.running ? t('players.running') : t('players.stopped'),
)

const sections = computed<Section[]>(() => {
  const current = players.value
  if (!current) return []
  return [
    {
      key: 'online',
      titleKey: 'players.online',
      items: current.online,
      actions: [{ action: 'kick', labelKey: 'players.actions.kick' }],
    },
    {
      key: 'whitelist',
      titleKey: 'players.whitelist',
      items: current.whitelist,
      actions: [{ action: 'whitelist_remove', labelKey: 'players.actions.whitelistRemove' }],
    },
    {
      key: 'ops',
      titleKey: 'players.ops',
      items: current.ops,
      actions: [{ action: 'deop', labelKey: 'players.actions.removeOp' }],
    },
    {
      key: 'bannedPlayers',
      titleKey: 'players.bannedPlayers',
      items: current.bannedPlayers,
      actions: [{ action: 'pardon', labelKey: 'players.actions.pardon' }],
    },
    {
      key: 'bannedIps',
      titleKey: 'players.bannedIps',
      items: current.bannedIps,
      actions: [{ action: 'pardon_ip', labelKey: 'players.actions.removeBan' }],
    },
  ]
})

const actionErrorMessage = computed(() => {
  if (!actionError.value) return ''
  const key = `servers.errors.${actionError.value}`
  return te(key) ? t(key) : t('servers.errors.unknown')
})

const loadErrorMessage = computed(() => {
  if (!loadError.value) return ''
  const key = `servers.errors.${loadError.value}`
  return te(key) ? t(key) : t('servers.errors.unknown')
})

async function load(): Promise<void> {
  if (serverId.value === null) return
  loading.value = true
  loadError.value = null
  try {
    players.value = await getServerPlayers(serverId.value)
  } catch (error) {
    loadError.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    loading.value = false
  }
}

async function act(action: string, target: string, withReason = false): Promise<void> {
  if (serverId.value === null || busyKey.value !== null) return
  const trimmedTarget = target.trim()
  if (trimmedTarget === '') return
  const input: ModerationInput = { action, target: trimmedTarget }
  if (withReason && reason.value.trim() !== '') {
    input.reason = reason.value.trim()
  }
  busyKey.value = `${action}:${trimmedTarget}`
  actionError.value = null
  try {
    await moderatePlayer(serverId.value, input, auth.csrfToken)
    await load()
  } catch (error) {
    actionError.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    busyKey.value = null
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
  <section class="players-page">
    <header class="page-header">
      <div>
        <h1>{{ t('players.title') }}</h1>
        <p v-if="players" class="muted" data-players-state>
          {{ stateLabel }}
        </p>
      </div>
      <v-btn variant="tonal" prepend-icon="mdi-arrow-left" @click="backToDashboard">{{ t('players.back') }}</v-btn>
    </header>

    <p v-if="serverId === null" class="error" role="alert">
      {{ t('servers.errors.not_found') }}
    </p>
    <template v-else>
      <p class="muted">{{ t('players.hint') }}</p>
      <p v-if="loading" class="muted">{{ t('players.loading') }}</p>
      <p v-else-if="loadError" class="error" role="alert" data-load-error>
        {{ loadErrorMessage }}
      </p>
      <p v-if="actionError" class="error" role="alert" data-moderation-error>
        {{ actionErrorMessage }}
      </p>

      <template v-if="players">
        <v-card v-for="section in sections" :key="section.key" class="players-section">
          <v-card-title>{{ t(section.titleKey) }}</v-card-title>
          <v-card-text>
            <p v-if="section.items.length === 0" class="muted">
              {{ t('players.empty') }}
            </p>
            <div v-for="item in section.items" :key="item" class="players-row">
              <span>{{ item }}</span>
              <v-btn
                v-for="sectionAction in section.actions"
                :key="sectionAction.action"
                size="small"
                variant="text"
                :loading="busyKey === `${sectionAction.action}:${item}`"
                :disabled="busyKey !== null"
                :data-player-action="sectionAction.action"
                :data-target="item"
                @click="act(sectionAction.action, item)"
              >
                {{ t(sectionAction.labelKey) }}
              </v-btn>
            </div>
          </v-card-text>
        </v-card>

        <v-card class="players-section">
          <v-card-text>
            <div class="players-form-row">
              <v-text-field
                v-model="username"
                name="player_name"
                :label="t('players.usernameLabel')"
                :hint="t('players.usernameHint')"
                persistent-hint
                autocomplete="off"
                density="compact"
              />
              <v-text-field
                v-model="reason"
                name="ban_reason"
                :label="t('players.reasonLabel')"
                :maxlength="MAX_REASON_LENGTH"
                autocomplete="off"
                density="compact"
              />
            </div>
            <div class="players-actions">
              <v-btn
                variant="tonal"
                :disabled="busyKey !== null || username.trim() === ''"
                data-action="whitelist_add"
                @click="act('whitelist_add', username)"
              >
                {{ t('players.actions.whitelistAdd') }}
              </v-btn>
              <v-btn
                variant="tonal"
                :disabled="busyKey !== null || username.trim() === ''"
                data-action="op"
                @click="act('op', username)"
              >
                {{ t('players.actions.op') }}
              </v-btn>
              <v-btn
                color="error"
                variant="tonal"
                :disabled="busyKey !== null || username.trim() === ''"
                data-action="ban"
                @click="act('ban', username, true)"
              >
                {{ t('players.actions.ban') }}
              </v-btn>
              <v-btn
                variant="tonal"
                :disabled="busyKey !== null || username.trim() === '' || !players.running"
                data-action="kick"
                @click="act('kick', username)"
              >
                {{ t('players.actions.kick') }}
              </v-btn>
            </div>
            <div class="players-form-row">
              <v-text-field
                v-model="ipAddress"
                name="ip_address"
                :label="t('players.ipLabel')"
                autocomplete="off"
                density="compact"
              />
              <v-btn
                color="error"
                variant="tonal"
                :disabled="busyKey !== null || ipAddress.trim() === ''"
                data-action="ban_ip"
                @click="act('ban_ip', ipAddress, true)"
              >
                {{ t('players.actions.banIp') }}
              </v-btn>
            </div>
          </v-card-text>
        </v-card>
      </template>

      <v-btn variant="text" :loading="loading" @click="load">
        {{ t('players.refresh') }}
      </v-btn>
    </template>
  </section>
</template>

<style scoped>
.players-section {
  margin-bottom: 16px;
}

.players-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
}

.players-row span:first-child {
  flex: 1;
}

.players-form-row {
  display: flex;
  gap: 12px;
  align-items: flex-start;
  margin-top: 12px;
}

.players-form-row > * {
  flex: 1;
}

.players-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 8px;
}
</style>
