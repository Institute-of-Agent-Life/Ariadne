import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: './e2e',
  testIgnore: '**/._*',
  outputDir: './build/test-results',
  workers: 1,
  // CI shares the machine with other suites. These waits are no speed checks.
  expect: { timeout: 15_000 },
  reporter: 'list'
})
