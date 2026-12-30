// The harness borrows node_modules from a product panel; the kit has none.

import path from 'node:path'
import { panelConfig } from '../../vite.shared'

const appDir = path.resolve(import.meta.dirname, '../../../guardian/web')
const config = panelConfig({ appDir, plugins: [], apiPort: 8971 })

export default {
  ...config,
  root: import.meta.dirname,
  esbuild: { jsx: 'automatic' as const },
  build: { ...config.build, outDir: path.resolve(import.meta.dirname, 'dist') },
  server: { ...config.server, port: 5971, fs: { allow: [path.resolve(import.meta.dirname, '../..'), appDir] } },
}
