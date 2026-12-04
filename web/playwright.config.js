import { defineConfig } from '@playwright/test';

const port = process.env.JAMLINE_VIGNETTE_PORT ?? '18080';

// Playwright owns the API process: it starts the local Go server for the run and stops it afterwards, so no server
// outlives the gate. The SPA must already be built into web/dist (mise run web:vignettes does that first).
export default defineConfig({
  testDir: '../scripts/vignettes',
  outputDir: 'test-results',
  timeout: 180_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: { baseURL: `http://localhost:${port}`, trace: 'retain-on-failure' },
  webServer: {
    command: 'go run ./cmd/api',
    cwd: '..',
    url: `http://127.0.0.1:${port}/api/time`,
    reuseExistingServer: false,
    timeout: 120_000,
    stdout: 'ignore',
    stderr: 'pipe',
    env: {
      JAMLINE_LISTEN: `127.0.0.1:${port}`,
      JAMLINE_DATABASE_URL: process.env.JAMLINE_DATABASE_URL ?? 'postgres://jamline:jamline@127.0.0.1:5432/jamline',
      JAMLINE_TOKEN_KEY: 'vignette-only-token-key-not-a-secret-0123456789',
      JAMLINE_WEB_DIR: 'web/dist',
      JAMLINE_LOCAL_OBJECTS: 'web/test-results/objects',
      ...(process.env.STATSBOOK_TEMPLATE ? { STATSBOOK_TEMPLATE: process.env.STATSBOOK_TEMPLATE } : {}),
    },
  },
});
