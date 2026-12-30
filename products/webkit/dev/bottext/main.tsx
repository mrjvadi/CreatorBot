// The texts page alone, against products/kit/bottext/demo. See README.md.

import { mount } from '@kit/boot'
import { createApi } from '@kit/api'
import { registerTgsPlayer } from '@kit/emoji'
import { BotTexts } from '@kit/bottext'
import { I18nProvider, LangSwitch } from '@kit/i18n'
import { ThemeProvider, ThemeToggle, ToastProvider } from '@kit/ui'

const { call } = createApi()
registerTgsPlayer(() => import('../../../guardian/web/node_modules/lottie-web/build/player/lottie_light').then((m) => m.default))

mount(() => (
  <I18nProvider>
    <ThemeProvider>
      <ToastProvider>
        <main style={{ maxWidth: 1180, margin: '0 auto', padding: 12 }}>
          <div className="btn-row" style={{ justifyContent: 'flex-end' }}>
            <span style={{ width: 130 }}>
              <LangSwitch />
            </span>
            <ThemeToggle />
          </div>
          <BotTexts call={call} />
        </main>
      </ToastProvider>
    </ThemeProvider>
  </I18nProvider>
))
