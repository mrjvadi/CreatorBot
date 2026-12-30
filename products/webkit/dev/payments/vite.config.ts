// The harness borrows node_modules from a product panel; the kit has none.
import path from 'node:path'
import { panelConfig } from '../../vite.shared'
import { mockApi } from './mock'

const appDir = path.resolve(import.meta.dirname, '../../../vpn/web')
const config = panelConfig({ appDir, plugins: [], apiPort: 8972 })

export default {
  ...config,
  plugins: [mockApi()],
  root: import.meta.dirname,
  cacheDir: '/tmp/webkit-payments-harness',
  esbuild: { jsx: 'automatic' as const },
  server: { port: 5972, fs: { allow: [path.resolve(import.meta.dirname, '../..'), appDir] } },
}
