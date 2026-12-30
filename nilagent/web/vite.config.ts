import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { panelConfig } from '../../products/webkit/vite.shared'

export default defineConfig(panelConfig({ appDir: import.meta.dirname, plugins: [react()], apiPort: 8098 }))
