import { defineConfig } from 'electron-vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  main: { build: { outDir: 'dist/main' } },
  preload: {
    build: {
      outDir: 'dist/preload',
      rolldownOptions: { output: { format: 'cjs', entryFileNames: '[name].cjs' } }
    }
  },
  renderer: { plugins: [react()], build: { outDir: 'dist/renderer' } }
})
