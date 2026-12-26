<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { RouterView } from 'vue-router'

const { t } = useI18n()
</script>

<template>
  <div class="app-shell">
    <header class="app-header">
      <span class="brand">{{ t('app.title') }}</span>
      <span class="muted">{{ t('app.tagline') }}</span>
    </header>
    <main class="app-main">
      <RouterView />
    </main>
  </div>
</template>
