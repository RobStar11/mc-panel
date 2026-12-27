import { describe, expect, it } from 'vitest'
import { createPanelVuetify } from './vuetify'

describe('createPanelVuetify', () => {
  it('uses the system theme and allows runtime changes', async () => {
    const vuetify = createPanelVuetify()

    expect(vuetify.theme.isSystem.value).toBe(true)
    await vuetify.theme.change('dark')
    expect(vuetify.theme.name.value).toBe('dark')
  })
})
