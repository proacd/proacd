/// <reference types="vitest/config" />
import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'

// In development the UI talks to a hub started with `make run`, on this address.
const hub = process.env.PROACD_HUB ?? 'http://localhost:8082'

// The emoji picker reads its data from /emoji/<language>/data.json. They come from the emojibase-data
// package and are served by the hub itself, so nobody's browser asks a third party for them.
const emojiFiles = ['en', 'es', 'pt'].flatMap((l) => ['data', 'messages'].map((f) => `${l}/${f}.json`))
function emojiData(): Plugin {
  const require = createRequire(import.meta.url)
  const read = (file: string) => readFileSync(require.resolve(`emojibase-data/${file}`))
  return {
    name: 'proacd-emoji-data',
    configureServer(server) {
      server.middlewares.use('/emoji', (req, res, next) => {
        const file = (req.url ?? '').replace(/^\//, '').split('?')[0]
        if (!emojiFiles.includes(file)) return next()
        res.setHeader('Content-Type', 'application/json')
        res.end(read(file))
      })
    },
    generateBundle() {
      for (const file of emojiFiles) this.emitFile({ type: 'asset', fileName: `emoji/${file}`, source: read(file) })
    },
  }
}

export default defineConfig({
  plugins: [react(), emojiData()],
  server: { proxy: { '/api': hub } },
  build: { outDir: 'dist', sourcemap: false },
  test: { exclude: ['designs/**', 'node_modules/**', 'dist/**'], environment: 'jsdom', globals: true, setupFiles: ['./src/test-setup.ts'] },
})
