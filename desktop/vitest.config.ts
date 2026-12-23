import { defineConfig } from 'vitest/config'

export default defineConfig({
  // The channel sample is read from the examples of the repository.
  server: { fs: { allow: ['..'] } },
  // The limit only ends a test that hangs. A busy machine takes seconds for some.
  test: { exclude: ['**/._*'], include: ['test/**/*.test.{ts,tsx}'], testTimeout: 60_000 }
})
