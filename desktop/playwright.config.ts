import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: './e2e',
  testIgnore: '**/._*',
  outputDir: './build/test-results',
  workers: 1,
  reporter: 'list'
})
