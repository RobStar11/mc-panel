<script setup lang="ts">
import { storeToRefs } from 'pinia'
import Button from 'primevue/button'
import Card from 'primevue/card'
import Tag from 'primevue/tag'
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useHealthStore } from '../stores/health'

const { t } = useI18n()
const healthStore = useHealthStore()
const { health, loading, errorCode } = storeToRefs(healthStore)

const overallStatus = computed(() => health.value?.status ?? 'unhealthy')

function healthSeverity(status: string): 'success' | 'warn' | 'danger' {
  if (status === 'ok') return 'success'
  if (status === 'degraded' || status === 'unavailable') return 'warn'
  return 'danger'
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
      <Button
        :label="t('status.refresh')"
        :loading="loading"
        @click="healthStore.refresh()"
      />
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
        <Tag
          :value="t(`status.overall.${overallStatus}`)"
          :severity="healthSeverity(overallStatus)"
        />
      </div>

      <div class="status-grid">
        <Card>
          <template #title>
            <div class="card-title">
              <span>{{ t('status.components.database') }}</span>
              <Tag
                :value="t(`status.componentStatus.${health.components.database.status}`)"
                :severity="healthSeverity(health.components.database.status)"
              />
            </div>
          </template>
          <template #content>
            <p class="detail">
              {{ t('status.engine', { engine: health.components.database.engine ?? t('status.unknownEngine') }) }}
            </p>
            <p class="muted">{{ t('status.databaseDescription') }}</p>
          </template>
        </Card>

        <Card>
          <template #title>
            <div class="card-title">
              <span>{{ t('status.components.docker') }}</span>
              <Tag
                :value="t(`status.componentStatus.${health.components.docker.status}`)"
                :severity="healthSeverity(health.components.docker.status)"
              />
            </div>
          </template>
          <template #content>
            <p class="detail">{{ t('status.dockerDescription') }}</p>
          </template>
        </Card>
      </div>
    </template>
  </section>
</template>
