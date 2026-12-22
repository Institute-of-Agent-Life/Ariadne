import { defineConfig } from 'vitest/config'

export default defineConfig({
  // The channel sample is read from the examples of the repository.
  server: { fs: { allow: ['..'] } },
  test: { exclude: ['**/._*'], include: ['test/**/*.test.{ts,tsx}'] }
})
