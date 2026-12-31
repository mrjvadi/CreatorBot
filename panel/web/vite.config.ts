import tailwindcss from '@tailwindcss/vite'
import path from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// The hub serves this app at its root; assets live under /assets. Fixed
// file names keep the embedded dist/ stable across builds (the Go side
// ETags them).
export default defineConfig({
  plugins: [react(), tailwindcss()],
  base: '/',
  // Single files shared with the product panels (products/webkit). They use
  // this app's React.
  resolve: {
    alias: {
      '@kit': path.resolve(import.meta.dirname, '../../products/webkit/src'),
      react: path.resolve(import.meta.dirname, 'node_modules/react'),
      'react-dom': path.resolve(import.meta.dirname, 'node_modules/react-dom'),
      'lucide-react': path.resolve(import.meta.dirname, 'node_modules/lucide-react'),
      motion: path.resolve(import.meta.dirname, 'node_modules/motion'),
      clsx: path.resolve(import.meta.dirname, 'node_modules/clsx'),
      'tailwind-merge': path.resolve(import.meta.dirname, 'node_modules/tailwind-merge'),
      'class-variance-authority': path.resolve(import.meta.dirname, 'node_modules/class-variance-authority'),
      '@radix-ui/react-slot': path.resolve(import.meta.dirname, 'node_modules/@radix-ui/react-slot'),
      '@radix-ui/react-separator': path.resolve(import.meta.dirname, 'node_modules/@radix-ui/react-separator'),
      '@radix-ui/react-switch': path.resolve(import.meta.dirname, 'node_modules/@radix-ui/react-switch'),
    },
    dedupe: ['react', 'react-dom', 'motion'],
  },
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
