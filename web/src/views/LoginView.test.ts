import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import i18n from '../locales'
import { createPanelVuetify } from '../plugins/vuetify'
import { useAuthStore } from '../stores/auth'
import LoginView from './LoginView.vue'

const pushMock = vi.hoisted(() => vi.fn())

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
}))

function mountView() {
  return mount(LoginView, {
    global: {
      plugins: [createPanelVuetify(), i18n],
    },
  })
}

describe('LoginView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    pushMock.mockReset()
  })

  it('renders the sign-in form', () => {
    const auth = useAuthStore()
    auth.setupRequired = false

    const wrapper = mountView()

    expect(wrapper.text()).toContain('Sign in')
    expect(wrapper.find('input[name="username"]').exists()).toBe(true)
    expect(wrapper.find('input[name="password"]').exists()).toBe(true)
    expect(wrapper.find('input[name="confirm_password"]').exists()).toBe(false)
  })

  it('renders the initial administrator setup form', () => {
    const auth = useAuthStore()
    auth.setupRequired = true

    const wrapper = mountView()

    expect(wrapper.text()).toContain('Create administrator')
    expect(wrapper.find('input[name="confirm_password"]').exists()).toBe(true)
  })
})
