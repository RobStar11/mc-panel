import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import i18n from '../locales'
import { createPanelVuetify } from '../plugins/vuetify'
import { useAuthStore } from '../stores/auth'
import FilesView from './FilesView.vue'

const pushMock = vi.hoisted(() => vi.fn())
const routeMock = vi.hoisted(() => ({ params: {} as Record<string, string> }))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
  useRoute: () => routeMock,
}))

function jsonResponse(body: unknown, status = 200): Response {
  return {
    ok: status >= 200 && status < 300,
    status,
    json: vi.fn().mockResolvedValue(body),
  } as unknown as Response
}

interface FetchCall {
  url: string
  method: string
  body: string | null
  form: FormData | null
  csrf: string | null
}

function installFetch(options: { putStatus?: number; putCode?: string } = {}) {
  const calls: FetchCall[] = []
  let saved = { content: 'motd=x\n', sha256: 'a'.repeat(64) }
  vi.mocked(fetch).mockImplementation(async (input, init) => {
    const url = String(input)
    const method = init?.method ?? 'GET'
    const headers = (init?.headers ?? {}) as Record<string, string>
    const rawBody = init?.body
    calls.push({
      url,
      method,
      body: typeof rawBody === 'string' ? rawBody : null,
      form: rawBody instanceof FormData ? rawBody : null,
      csrf: headers['X-CSRF-Token'] ?? null,
    })
    const parsed = new URL(url, 'http://localhost')
    const pathParam = parsed.searchParams.get('path') ?? ''

    if (!url.includes('/files/download') && parsed.pathname.endsWith('/files') && method === 'GET') {
      if (pathParam === 'world') {
        return jsonResponse({
          path: 'world',
          truncated: false,
          entries: [
            { path: 'world/level.dat', name: 'level.dat', dir: false, size: 4, symlink: false },
            { path: 'world/region', name: 'region', dir: true, size: 0, symlink: false },
          ],
        })
      }
      return jsonResponse({
        path: '',
        truncated: false,
        entries: [
          { path: 'world', name: 'world', dir: true, size: 0, symlink: false },
          { path: 'server.properties', name: 'server.properties', dir: false, size: 7, symlink: false },
          { path: 'evil-link', name: 'evil-link', dir: false, size: 0, symlink: true },
        ],
      })
    }
    if (parsed.pathname.endsWith('/files/content') && method === 'GET') {
      if (pathParam === 'world/level.dat') {
        return jsonResponse({ error: 'binary_file' }, 422)
      }
      return jsonResponse({ path: pathParam, content: saved.content, sha256: saved.sha256, size: saved.content.length })
    }
    if (parsed.pathname.endsWith('/files/content') && method === 'PUT') {
      if (options.putStatus && options.putStatus !== 204) {
        return jsonResponse({ error: options.putCode ?? 'file_changed' }, options.putStatus)
      }
      const body = JSON.parse(String(rawBody)) as { content: string }
      saved = { content: body.content, sha256: 'b'.repeat(64) }
      return jsonResponse(null, 204)
    }
    if (parsed.pathname.endsWith('/files/upload')) {
      return jsonResponse(null, 204)
    }
    throw new Error(`unexpected fetch ${method} ${url}`)
  })
  return calls
}

function mountView() {
  const pinia = createPinia()
  const auth = useAuthStore(pinia)
  auth.csrfToken = 'csrf-token'
  return mount(FilesView, {
    global: {
      plugins: [pinia, createPanelVuetify(), i18n],
    },
  })
}

describe('FilesView', () => {
  beforeEach(() => {
    routeMock.params = { id: '1' }
    pushMock.mockReset()
    vi.stubGlobal('fetch', vi.fn())
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.clearAllMocks()
    document.body.innerHTML = ''
  })

  it('renders root entries and a download link for files', async () => {
    installFetch()
    const wrapper = mountView()
    await flushPromises()

    const text = wrapper.text()
    expect(text).toContain('server.properties')
    expect(text).toContain('world')
    const download = wrapper.find('[data-action="download"][data-path="server.properties"]')
    expect(download.exists()).toBe(true)
    expect(download.attributes('href')).toContain('/api/v1/servers/1/files/download?path=server.properties')
  })

  it('navigates into a directory and back up', async () => {
    const calls = installFetch()
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-open-dir="world"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('level.dat')
    expect(calls.some((c) => c.url.includes('/files?path=world'))).toBe(true)

    await wrapper.find('[data-action="up"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('server.properties')
  })

  it('opens a text file and saves it back with its hash', async () => {
    const calls = installFetch()
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-action="open-file"][data-path="server.properties"]').trigger('click')
    await flushPromises()
    const editor = wrapper.find('[data-editor] textarea')
    expect((editor.element as HTMLTextAreaElement).value).toContain('motd=x')

    await editor.setValue('motd=y\n')
    await wrapper.find('[data-action="save-file"]').trigger('click')
    await flushPromises()

    const put = calls.find((c) => c.method === 'PUT')
    expect(put?.csrf).toBe('csrf-token')
    expect(JSON.parse(put?.body ?? '{}')).toEqual({
      path: 'server.properties',
      content: 'motd=y\n',
      sha256: 'a'.repeat(64),
    })
  })

  it('shows a binary notice instead of an editor for binary files', async () => {
    installFetch()
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-open-dir="world"]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-action="open-file"][data-path="world/level.dat"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-binary-notice]').exists()).toBe(true)
    expect(wrapper.find('[data-action="save-file"]').exists()).toBe(false)
  })

  it('uploads a file into the current directory', async () => {
    const calls = installFetch()
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-open-dir="world"]').trigger('click')
    await flushPromises()

    const input = wrapper.find('[data-upload-input]')
    const file = new File(['jar-bytes'], 'plugin.jar')
    Object.defineProperty(input.element, 'files', { value: [file], configurable: true })
    await input.trigger('change')
    await flushPromises()

    const upload = calls.find((c) => c.url.includes('/files/upload'))
    expect(upload?.method).toBe('POST')
    expect(upload?.csrf).toBe('csrf-token')
    expect(upload?.form?.get('path')).toBe('world')
    expect((upload?.form?.get('file') as File).name).toBe('plugin.jar')
  })

  it('shows the conflict message when a save loses the hash check', async () => {
    installFetch({ putStatus: 409, putCode: 'file_changed' })
    const wrapper = mountView()
    await flushPromises()

    await wrapper.find('[data-action="open-file"][data-path="server.properties"]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-editor] textarea').setValue('motd=z\n')
    await wrapper.find('[data-action="save-file"]').trigger('click')
    await flushPromises()

    const alert = wrapper.find('[data-action-error]')
    expect(alert.exists()).toBe(true)
    expect(alert.text()).toContain('changed since you opened it')
  })
})
