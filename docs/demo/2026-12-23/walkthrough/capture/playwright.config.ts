/**
 * Standalone config of the owner-demo capture suite. Run it through run.mjs, which resolves an installed
 * @playwright/test (see README.md). The suite targets a LIVE deployment: there is no webServer and the base URL
 * comes from DEMO_CONSOLE_URL only.
 */
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { defineConfig, devices } from '@playwright/test'

const consoleUrl = (process.env.DEMO_CONSOLE_URL ?? '').trim().replace(/\/+$/, '')
if (!consoleUrl && !process.env.DEMO_LIST_ONLY) {
  throw new Error('DEMO_CONSOLE_URL is not set: the capture suite needs the URL of a live console (see capture/README.md).')
}

export default defineConfig({
  testDir: __dirname,
  testMatch: 'capture.spec.ts',
  outputDir: join(tmpdir(), 'demo-walkthrough-pw-output'),
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: false,
  timeout: 120_000,
  expect: { timeout: 15_000 },
  // The built-in list/json reporters print raw error text, which can carry the deployment URL. This reporter prints
  // the same per-test lines and writes results.json with hosts, IPs, emails and tokens redacted.
  reporter: [['./reporter.ts']],
  use: {
    ...devices['Desktop Chrome'],
    baseURL: consoleUrl || undefined,
    viewport: { width: 1440, height: 900 },
    screenshot: 'off',
    trace: 'off',
    video: 'off',
    actionTimeout: 15_000,
    navigationTimeout: 60_000,
  },
  projects: [{ name: 'chromium' }],
})
