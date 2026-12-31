// The Vite settings every product panel shares. An app's vite.config.ts is:
//
//   import { defineConfig } from 'vite'
//   import react from '@vitejs/plugin-react'
//   import { panelConfig } from '../../webkit/vite.shared'
//   export default defineConfig(panelConfig({ appDir: import.meta.dirname, plugins: [react()], apiPort: 8081 }))
//
// The app is served by the product's own admin HTTP server, which the panel
// hub mounts under /bots/<instance>/. base './' keeps every asset URL
// relative so the app works under any prefix; fixed file names keep the
// embedded dist/ stable across builds (the Go side ETags them).

import path from 'node:path'
import type { PluginOption, UserConfig } from 'vite'

const kitSrc = path.resolve(import.meta.dirname, 'src')

// Packages the kit imports (React, Motion, the shadcn/ui primitives' deps).
// They must come from the app's own node_modules so the app and the kit
// share one React and one Motion. The app also passes the Tailwind Vite
// plugin (see the template) so the kit's shadcn utilities are generated.
const SHARED_PACKAGES = ['react', 'react-dom', 'lucide-react', 'vazirmatn', 'motion', 'clsx', 'tailwind-merge', 'class-variance-authority', '@radix-ui/react-slot', '@radix-ui/react-separator', '@radix-ui/react-switch']

export function panelConfig(opts: { appDir: string; plugins: PluginOption[]; apiPort: number }): UserConfig {
  const alias: Record<string, string> = { '@kit': kitSrc }
  for (const name of SHARED_PACKAGES) alias[name] = path.resolve(opts.appDir, 'node_modules', name)
  return {
    plugins: opts.plugins,
    base: './',
    resolve: { alias, dedupe: SHARED_PACKAGES },
    build: {
      outDir: '../internal/web/dist',
      emptyOutDir: true,
      sourcemap: false,
      rollupOptions: {
        output: {
          entryFileNames: 'assets/app.js',
          chunkFileNames: 'assets/[name].js',
          // Brackets in a font file name ([wght]) are legal but a nuisance in URLs.
          assetFileNames: (a) => 'assets/' + (a.names?.[0] ?? 'asset').replace(/[^\w.-]/g, ''),
        },
      },
    },
    server: {
      fs: { allow: [opts.appDir, kitSrc] },
      // In development the Go server is not in front; point the API at it.
      proxy: {
        '/api/status/ws': { target: `http://127.0.0.1:${opts.apiPort}`, ws: true },
        '/api': `http://127.0.0.1:${opts.apiPort}`,
      },
    },
  }
}
