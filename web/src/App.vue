<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { RouterView, useRouter } from 'vue-router'
import { useAuthStore } from './stores/auth'

const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()

async function logout(): Promise<void> {
  try {
    await auth.logout()
  } catch {
    // Local state is cleared even if the server cannot be reached.
  }
  await router.push({ name: 'login' })
}
</script>

<template>
  <v-app>
    <header class="app-header">
      <span class="brand">{{ t('app.title') }}</span>
      <span class="muted">{{ t('app.tagline') }}</span>
      <div v-if="auth.authenticated" class="header-user">
        <span class="muted">{{ auth.user?.username }}</span>
        <v-btn variant="text" size="small" @click="logout">{{ t('auth.logout') }}</v-btn>
      </div>
    </header>
    <main class="app-main">
      <RouterView />
    </main>
  </v-app>
</template>
