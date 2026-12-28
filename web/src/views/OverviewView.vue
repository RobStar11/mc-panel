<script setup lang="ts">
import { storeToRefs } from 'pinia'
import { onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DashboardServer } from '../api/dashboard'
import { useDashboardStore } from '../stores/dashboard'

const { t, te, locale } = useI18n()
const dashboardStore = useDashboardStore()
const { snapshot, loading, errorCode, connected } = storeToRefs(dashboardStore)

const byteUnitKeys = [
  'dashboard.byteUnits.byte',
  'dashboard.byteUnits.kibibyte',
  'dashboard.byteUnits.mebibyte',
  'dashboard.byteUnits.gibibyte',
  'dashboard.byteUnits.tebibyte',
]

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

onMounted(() => {
  void dashboardStore.start()
})

onUnmounted(() => {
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
        <v-btn
          color="primary"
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
              </dl>
            </v-card-text>
          </v-card>
        </div>
      </section>
    </template>
  </section>
</template>
