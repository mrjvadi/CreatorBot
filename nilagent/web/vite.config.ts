import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { panelConfig } from '../../products/webkit/vite.shared'

export default defineConfig(panelConfig({ appDir: import.meta.dirname, plugins: [react(), tailwindcss()], apiPort: 8098 }))
