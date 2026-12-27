import 'vuetify/styles/core'
import { createVuetify } from 'vuetify'

export function createPanelVuetify() {
  return createVuetify({
    theme: {
      defaultTheme: 'system',
    },
  })
}

export default createPanelVuetify()
