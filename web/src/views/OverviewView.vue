<script setup lang="ts">
import { storeToRefs } from 'pinia'
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useHealthStore } from '../stores/health'

const { t } = useI18n()
const healthStore = useHealthStore()
const { health, loading, errorCode } = storeToRefs(healthStore)

const overallStatus = computed(() => health.value?.status ?? 'unhealthy')

function healthColor(status: string): 'success' | 'warning' | 'error' {
  if (status === 'ok') return 'success'
  if (status === 'degraded' || status === 'unavailable') return 'warning'
  return 'error'
}

onMounted(() => {
  void healthStore.refresh()
})
</script>

<template>
  <section class="status-page">
    <header class="page-header">
      <div>
        <h1>{{ t('status.title') }}</h1>
        <p class="muted">{{ t('app.tagline') }}</p>
      </div>
      <v-btn
        color="primary"
        :loading="loading"
        @click="healthStore.refresh()"
      >
        {{ t('status.refresh') }}
      </v-btn>
    </header>

    <p v-if="loading && !health" class="muted" role="status">
      {{ t('status.loading') }}
    </p>
    <p v-else-if="errorCode" class="error" role="alert">
      {{ t('status.error') }}
    </p>

    <template v-if="health">
      <div class="status-summary">
        <span class="muted">{{ t('status.overallLabel') }}</span>
        <v-chip
          :color="healthColor(overallStatus)"
          variant="tonal"
          size="small"
          label
        >
          {{ t(`status.overall.${overallStatus}`) }}
        </v-chip>
      </div>

      <div class="status-grid">
        <v-card>
          <v-card-title class="card-title">
            <span>{{ t('status.components.database') }}</span>
            <v-chip
              :color="healthColor(health.components.database.status)"
              variant="tonal"
              size="small"
              label
            >
              {{ t(`status.componentStatus.${health.components.database.status}`) }}
            </v-chip>
          </v-card-title>
          <v-card-text>
            <p class="detail">
              {{ t('status.engine', { engine: health.components.database.engine ?? t('status.unknownEngine') }) }}
            </p>
            <p class="muted">{{ t('status.databaseDescription') }}</p>
          </v-card-text>
        </v-card>

        <v-card>
          <v-card-title class="card-title">
            <span>{{ t('status.components.docker') }}</span>
            <v-chip
              :color="healthColor(health.components.docker.status)"
              variant="tonal"
              size="small"
              label
            >
              {{ t(`status.componentStatus.${health.components.docker.status}`) }}
            </v-chip>
          </v-card-title>
          <v-card-text>
            <p class="detail">{{ t('status.dockerDescription') }}</p>
          </v-card-text>
        </v-card>
      </div>
    </template>
  </section>
</template>
