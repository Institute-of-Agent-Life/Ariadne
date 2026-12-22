import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: { exclude: ['**/._*'], include: ['test/**/*.test.{ts,tsx}'] }
})
