import { defineConfig } from '@playwright/test';

const port = process.env.JAMLINE_VIGNETTE_PORT ?? '18080';
const trimSlash = (s) => {
  while (s?.endsWith('/')) {
    s = s.slice(0, -1);
  }
  return s;
};
const liveUrl = trimSlash(process.env.JAMLINE_BASE_URL);

// When JAMLINE_BASE_URL is set (e.g. https://jamline.micup.live), run against the live deployment without booting
// a local Go API server. Otherwise Playwright owns the local Go server for the run and stops it afterwards.
export default defineConfig({
  testDir: '../scripts/vignettes',
  outputDir: 'test-results',
  timeout: 180_000,
  expect: { timeout: 12_000 },
  globalTeardown: '../scripts/vignettes/finalize-help.mjs',
  // Every story signs up its own account and owns its own bout, so files run side by side; chapters are merged once in globalTeardown.
  fullyParallel: false,
  workers: Number(process.env.JAMLINE_VIGNETTE_WORKERS) || 4,
  retries: 0,
  reporter: [['list']],
  use: { baseURL: liveUrl ?? `http://localhost:${port}`, trace: 'retain-on-failure' },
  ...(liveUrl
    ? {}
    : {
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
            JAMLINE_DATABASE_URL: process.env.JAMLINE_DATABASE_URL ?? 'postgres://jamline@127.0.0.1:5432/jamline?sslmode=disable',
            JAMLINE_TOKEN_KEY: 'vignette-only-token-key-not-a-secret-0123456789',
            JAMLINE_WEB_DIR: 'web/dist',
            JAMLINE_LOCAL_OBJECTS: 'web/test-results/objects',
            ...(process.env.STATSBOOK_TEMPLATE ? { STATSBOOK_TEMPLATE: process.env.STATSBOOK_TEMPLATE } : {}),
          },
        },
      }),
});
