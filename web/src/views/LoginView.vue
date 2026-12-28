<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { ApiError } from '../api/client'
import { useAuthStore } from '../stores/auth'

const { t, te } = useI18n()
const router = useRouter()
const auth = useAuthStore()

const username = ref('')
const password = ref('')
const confirmPassword = ref('')
const submitting = ref(false)
const errorCode = ref<string | null>(null)

const isSetup = computed(() => auth.setupRequired)
const errorMessage = computed(() => {
  if (!errorCode.value) return ''
  const key = `auth.errors.${errorCode.value}`
  return te(key) ? t(key) : t('auth.errors.unknown')
})

async function submit(): Promise<void> {
  errorCode.value = null
  if (!username.value.trim() || !password.value) {
    errorCode.value = 'invalid_request'
    return
  }
  if (isSetup.value && password.value !== confirmPassword.value) {
    errorCode.value = 'password_mismatch'
    return
  }

  submitting.value = true
  try {
    if (isSetup.value) {
      await auth.setup(username.value.trim(), password.value)
    } else {
      await auth.login(username.value.trim(), password.value)
    }
    await router.push({ name: 'overview' })
  } catch (error) {
    errorCode.value = error instanceof ApiError ? error.code : 'unknown'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <section class="auth-page">
    <v-card class="auth-card" max-width="420">
      <v-card-title>{{ isSetup ? t('auth.setupTitle') : t('auth.loginTitle') }}</v-card-title>
      <v-card-text>
        <p class="muted">
          {{ isSetup ? t('auth.setupDescription') : t('auth.loginDescription') }}
        </p>
        <form class="auth-form" @submit.prevent="submit">
          <v-text-field
            v-model="username"
            :label="t('auth.username')"
            name="username"
            autocomplete="username"
            density="comfortable"
          />
          <v-text-field
            v-model="password"
            :label="t('auth.password')"
            name="password"
            type="password"
            :autocomplete="isSetup ? 'new-password' : 'current-password'"
            density="comfortable"
          />
          <v-text-field
            v-if="isSetup"
            v-model="confirmPassword"
            :label="t('auth.confirmPassword')"
            name="confirm_password"
            type="password"
            autocomplete="new-password"
            density="comfortable"
          />
          <p v-if="errorCode" class="error" role="alert">{{ errorMessage }}</p>
          <v-btn
            type="submit"
            color="primary"
            block
            :loading="submitting"
            :disabled="submitting"
          >
            {{ isSetup ? t('auth.setupSubmit') : t('auth.loginSubmit') }}
          </v-btn>
        </form>
      </v-card-text>
    </v-card>
  </section>
</template>
