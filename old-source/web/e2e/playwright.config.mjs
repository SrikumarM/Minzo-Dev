// SPDX-License-Identifier: Apache-2.0
//
// The browser flows (KTD17). scripts/web.sh e2e runs them in the Playwright image inside the
// network namespace of TestWebHarness, so the server is http://localhost:8080. Everything they
// write goes under out/, which web.sh copies to bin/web-e2e/.
import { defineConfig } from '@playwright/test';

export default defineConfig({
  testDir: 'flows',
  outputDir: 'out/results',
  globalSetup: './setup.mjs',
  workers: 1,
  retries: 0,
  forbidOnly: true,
  // The agent-offline flow alone waits about 35 s.
  timeout: 120_000,
  reporter: [['list'], ['html', { outputFolder: 'out/report', open: 'never' }]],
  use: {
    baseURL: 'http://localhost:8080',
    viewport: { width: 1280, height: 800 },
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
});
