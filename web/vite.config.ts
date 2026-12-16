/// <reference types="vitest/config" />
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// In development the UI talks to a hub started with `make run`, on this address.
const hub = process.env.PROACD_HUB ?? 'http://localhost:8082'

export default defineConfig({
  plugins: [react()],
  server: { proxy: { '/api': hub } },
  build: { outDir: 'dist', sourcemap: false },
  test: { exclude: ['designs/**', 'node_modules/**', 'dist/**'], environment: 'jsdom', globals: true, setupFiles: ['./src/test-setup.ts'] },
})
