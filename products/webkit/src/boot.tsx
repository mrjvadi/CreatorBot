// Mounts a product panel and loads the kit styles in their cascade order;
// the app imports its pages first and its own app.css after this module (see the template main.tsx).

import { StrictMode, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import 'vazirmatn/Vazirmatn-Variable-font-face.css'
import './styles/tokens.css'
import './styles/base.css'
import './styles/shell.css'
import './styles/components.css'
import './chart.css'

export function mount(App: () => ReactNode) {
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <App />
    </StrictMode>,
  )
}
