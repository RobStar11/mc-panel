import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Server } from '../api/servers'
import i18n from '../locales'
import { createPanelVuetify } from '../plugins/vuetify'
import { useAuthStore } from '../stores/auth'
import ServerFormView from './ServerFormView.vue'

const pushMock = vi.hoisted(() => vi.fn())
const routeMock = vi.hoisted(() => ({ params: {} as Record<string, string> }))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
  useRoute: () => routeMock,
}))

const VDialogStub = {
  props: ['modelValue'],
  template: '<div v-if="modelValue" class="v-dialog-stub"><slot /></div>',
}

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: vi.fn().mockResolvedValue(body),
  } as unknown as Response
}

function mountView() {
  const pinia = createPinia()
  const auth = useAuthStore(pinia)
  auth.csrfToken = 'csrf-token'
  return mount(ServerFormView, {
    global: {
      plugins: [pinia, createPanelVuetify(), i18n],
      stubs: { VDialog: VDialogStub },
    },
  })
}

const MIB = 1024 * 1024
const GIB = 1024 * MIB

function editServer(): Server {
  return {
    id: 2,
    name: 'Survival',
    configured: true,
    type: 'PAPER',
    version: '1.20.4',
    eulaAccepted: true,
    ports: [{ containerPort: 25565, protocol: 'tcp', hostPort: 25580 }],
    cpuLimitCores: 2,
    memoryLimitBytes: 1024 * MIB,
    storageLimitBytes: 2 * GIB,
    env: { MOTD: 'Hello' },
  }
}

describe('ServerFormView', () => {
  beforeEach(() => {
    routeMock.params = {}
    pushMock.mockReset()
    vi.stubGlobal('fetch', vi.fn())
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('requires EULA acceptance before creating a server', async () => {
    const wrapper = mountView()

    await wrapper.find('input[name="name"]').setValue('Survival')
    await wrapper.find('form').trigger('submit')

    expect(wrapper.text()).toContain('Accept the Minecraft EULA to continue.')
    expect(fetch).not.toHaveBeenCalled()
  })

  it('explains env vars and shows the memory minimum error from the API', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ error: 'invalid_limits' }, 400))
    const wrapper = mountView()

    expect(wrapper.text()).toContain('GAMEMODE=creative')
    await wrapper.find('input[name="name"]').setValue('Survival')
    await wrapper.find('input[name="memory_limit"]').setValue('256')
    await wrapper.find('input[name="eula"]').setValue(true)
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('at least 512 MiB')
  })

  it('converts a GiB memory limit to bytes when GiB is selected', async () => {
    let capturedBody = ''
    vi.mocked(fetch).mockImplementationOnce(async (_url, init) => {
      capturedBody = String(init?.body ?? '')
      return jsonResponse({ error: 'invalid_limits' }, 400)
    })
    const wrapper = mountView()

    await wrapper.find('input[name="name"]').setValue('Survival')
    await wrapper.find('input[name="memory_limit"]').setValue('3')
    await wrapper.find('[data-memory-unit="GiB"]').trigger('click')
    await wrapper.find('input[name="eula"]').setValue(true)
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    const body = JSON.parse(capturedBody) as { memoryLimitBytes: number }
    expect(body.memoryLimitBytes).toBe(3 * GIB)
  })

  it('offers known versions in the dropdown and still accepts a typed custom version', async () => {
    let capturedBody = ''
    vi.mocked(fetch).mockImplementationOnce(async (_url, init) => {
      capturedBody = String(init?.body ?? '')
      return jsonResponse({ error: 'invalid_limits' }, 400)
    })
    const wrapper = mountView()

    const customVersion = wrapper
      .findComponent({ name: 'VCombobox' })
      .findAll('input')
      .find((input) => input.attributes('type') !== 'hidden')
    if (!customVersion) throw new Error('version text input not found')
    await customVersion.setValue('1.99.9')
    await wrapper.find('input[name="name"]').setValue('Survival')
    await wrapper.find('input[name="eula"]').setValue(true)
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    const body = JSON.parse(capturedBody) as { version: string }
    expect(body.version).toBe('1.99.9')
  })

  it('creates a server with limits, ports, env vars, and polls the operation', async () => {
    vi.useFakeTimers()
    vi.mocked(fetch)
      .mockResolvedValueOnce(
        jsonResponse({ id: 11, type: 'create', serverId: 3, phase: 'queued' }, 202),
      )
      .mockResolvedValueOnce(jsonResponse({ id: 11, type: 'create', serverId: 3, phase: 'done' }))
    const wrapper = mountView()

    await wrapper.find('input[name="name"]').setValue('Survival')
    const versionInput = wrapper
      .findComponent({ name: 'VCombobox' })
      .findAll('input')
      .find((input) => input.attributes('type') !== 'hidden')
    if (!versionInput) throw new Error('version text input not found')
    await versionInput.setValue('1.20.4')
    await wrapper.find('input[name="host_port"]').setValue('25570')
    await wrapper.find('input[name="cpu_limit"]').setValue('1.5')
    await wrapper.find('input[name="memory_limit"]').setValue('2048')
    await wrapper.find('input[name="storage_limit"]').setValue('3')
    await wrapper.find('input[name="eula"]').setValue(true)
    await wrapper.find('[data-add-env]').trigger('click')
    await wrapper.find('input[name="env_key"]').setValue('DIFFICULTY')
    await wrapper.find('input[name="env_value"]').setValue('hard')

    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(fetch).toHaveBeenNthCalledWith(1, '/api/v1/servers', {
      method: 'POST',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'csrf-token',
      },
      body: JSON.stringify({
        name: 'Survival',
        type: 'PAPER',
        version: '1.20.4',
        eulaAccepted: true,
        ports: [{ containerPort: 25565, protocol: 'tcp', hostPort: 25570 }],
        cpuLimitCores: 1.5,
        memoryLimitBytes: 2048 * MIB,
        storageLimitBytes: 3 * GIB,
        env: { DIFFICULTY: 'hard' },
      }),
    })
    expect(wrapper.text()).toContain('Queued')

    await vi.advanceTimersByTimeAsync(500)
    await flushPromises()

    expect(fetch).toHaveBeenNthCalledWith(2, '/api/v1/operations/11', {
      headers: { Accept: 'application/json' },
    })
    expect(wrapper.text()).toContain('Operation completed')

    await wrapper.find('[data-operation-close]').trigger('click')
    expect(pushMock).toHaveBeenCalledWith({ name: 'overview' })
  })

  it('loads an existing server, updates it, and returns to the dashboard', async () => {
    routeMock.params = { id: '2' }
    vi.mocked(fetch)
      .mockResolvedValueOnce(jsonResponse(editServer()))
      .mockResolvedValueOnce(jsonResponse({ ...editServer(), name: 'Renamed' }))
    const wrapper = mountView()
    await flushPromises()

    expect(fetch).toHaveBeenNthCalledWith(1, '/api/v1/servers/2', {
      headers: { Accept: 'application/json' },
    })
    expect((wrapper.find('input[name="name"]').element as HTMLInputElement).value).toBe('Survival')
    expect((wrapper.find('input[name="host_port"]').element as HTMLInputElement).value).toBe(
      '25580',
    )
    expect((wrapper.find('input[name="memory_limit"]').element as HTMLInputElement).value).toBe(
      '1024',
    )
    expect((wrapper.find('input[name="storage_limit"]').element as HTMLInputElement).value).toBe(
      '2',
    )
    expect((wrapper.find('input[name="env_key"]').element as HTMLInputElement).value).toBe('MOTD')
    expect((wrapper.find('input[name="env_value"]').element as HTMLInputElement).value).toBe(
      'Hello',
    )

    await wrapper.find('input[name="name"]').setValue('Renamed')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(fetch).toHaveBeenNthCalledWith(2, '/api/v1/servers/2', {
      method: 'PUT',
      headers: {
        Accept: 'application/json',
        'Content-Type': 'application/json',
        'X-CSRF-Token': 'csrf-token',
      },
      body: JSON.stringify({
        name: 'Renamed',
        type: 'PAPER',
        version: '1.20.4',
        eulaAccepted: true,
        ports: [{ containerPort: 25565, protocol: 'tcp', hostPort: 25580 }],
        cpuLimitCores: 2,
        memoryLimitBytes: 1024 * MIB,
        storageLimitBytes: 2 * GIB,
        env: { MOTD: 'Hello' },
      }),
    })
    expect(pushMock).toHaveBeenCalledWith({ name: 'overview' })
  })

  it('shows API error messages', async () => {
    vi.mocked(fetch).mockResolvedValueOnce(jsonResponse({ error: 'name_taken' }, 409))
    const wrapper = mountView()

    await wrapper.find('input[name="name"]').setValue('Duplicate')
    await wrapper.find('input[name="eula"]').setValue(true)
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(wrapper.text()).toContain('A server with that name already exists.')
  })
})
