import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// The hub serves this app at its root; assets live under /assets. Fixed
// file names keep the embedded dist/ stable across builds (the Go side
// ETags them).
export default defineConfig({
  plugins: [react()],
  base: '/',
  build: {
    outDir: '../internal/hub/dist',
    emptyOutDir: true,
    sourcemap: false,
    rollupOptions: {
      output: {
        entryFileNames: 'assets/app.js',
        chunkFileNames: 'assets/[name].js',
        assetFileNames: (a) => 'assets/' + (a.names?.[0] ?? 'asset').replace(/[^\w.-]/g, ''),
      },
    },
  },
  server: {
    proxy: { '/api': 'http://127.0.0.1:8090', '/auth': 'http://127.0.0.1:8090', '/bots': 'http://127.0.0.1:8090' },
  },
})
