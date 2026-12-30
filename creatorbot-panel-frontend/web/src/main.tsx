import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App'
import 'vazirmatn/Vazirmatn-Variable-font-face.css'
import '@fontsource-variable/jetbrains-mono/wght.css'
import './styles/tokens.css'
import './styles/base.css'
import './styles/components.css'
import './styles/pages/login.css'
import './styles/pages/bots.css'
import './styles/pages/new-bot.css'
import './styles/pages/admin.css'
import './styles/pages/admin-ads.css'
import './styles/pages/bot-domains.css'
import './styles/pages/bot.css'
import './styles/pages/wallet.css'
import './styles/pages/purchases.css'
import './styles/pages/advertise.css'
import './styles/telecloud.css'
import './styles/pages/telecloud-workflows.css'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
