import { defineConfig, devices } from '@playwright/test';

/** Dedicated port so a leftover `ng serve` / other app on :4200 cannot steal the suite. */
const PORT = Number(process.env.E2E_PORT || 4210);
const baseURL = process.env.BASE_URL || `http://127.0.0.1:${PORT}`;

/**
 * Browser e2e for the Angular app (ng serve + page.route API mocks).
 * Founder ask 2026-08-16: Playwright for public event registration.
 */
export default defineConfig({
  testDir: './e2e',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  workers: 1,
  reporter: process.env.CI ? [['line']] : [['list']],
  timeout: 45_000,
  expect: { timeout: 10_000 },
  use: {
    baseURL,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  webServer: process.env.BASE_URL
    ? undefined
    : {
        command: `pnpm exec ng serve --host 127.0.0.1 --port ${PORT}`,
        url: baseURL,
        // Never reuse an unknown listener — :4200 on this machine was Chatwright.
        reuseExistingServer: false,
        timeout: 180_000,
      },
  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
});
