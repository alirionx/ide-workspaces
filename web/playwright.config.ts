import { defineConfig, devices } from '@playwright/test';

// End-to-end test of the main flow on the local kind cluster (FP6-F-03): `make test-e2e` after
// `make kind-up kind-deploy`. E2E_BASE_DOMAIN selects another installation.
const baseDomain = process.env.E2E_BASE_DOMAIN ?? 'ide-workspace.127.0.0.1.nip.io';

export default defineConfig({
  testDir: 'e2e',
  // One flow against one cluster: no parallel runs, no retries that hide flaky starts.
  fullyParallel: false,
  workers: 1,
  retries: 0,
  forbidOnly: !!process.env.CI,
  // Creating and starting a workspace pulls nothing in kind, but takes up to a few minutes in CI.
  timeout: 10 * 60_000,
  expect: { timeout: 15_000 },
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  globalSetup: './e2e/global-setup.ts',
  globalTeardown: './e2e/global-teardown.ts',
  use: {
    ...devices['Desktop Chrome'],
    baseURL: `https://app.${baseDomain}`,
    // The local CA of hack/kind is not in the browser's trust store.
    ignoreHTTPSErrors: true,
    // A click that cannot land fails within half a minute, not at the end of the test.
    actionTimeout: 30_000,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    launchOptions: {
      // Resolve every host of the installation locally, without public DNS for nip.io.
      args: process.env.E2E_BASE_DOMAIN
        ? []
        : [`--host-resolver-rules=MAP *.${baseDomain} 127.0.0.1, MAP ${baseDomain} 127.0.0.1`],
    },
  },
});
