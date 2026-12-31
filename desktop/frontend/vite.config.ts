import fs from 'node:fs'
import path from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

const realRoot = fs.realpathSync(path.resolve(__dirname))

export default defineConfig({
  root: realRoot,
  plugins: [react(), tailwindcss()],
  build: {
    outDir: path.join(realRoot, 'dist'),
    emptyOutDir: true,
  },
})
