import { expect, type Browser, type Page } from '@playwright/test';
import type { Credentials } from './users';

// Shared steps of the end-to-end tests.

// Creating and starting a workspace pulls nothing in kind, but takes a while in CI.
export const startTimeout = 5 * 60_000;

export async function signIn(page: Page, user: Credentials): Promise<void> {
  await page.goto('/login');
  const username = page.getByLabel('Username');
  const password = page.getByLabel('Password', { exact: true });
  // Vuetify sets the autofocus once the field becomes visible, which can be after Playwright
  // focused the password field: the password then ends up in the username. Wait for it first.
  await expect(username).toBeFocused();
  await username.fill(user.username);
  await password.fill(user.password);
  await expect(username).toHaveValue(user.username);
  // Only "not empty": a failing expectation would print the password into the CI log.
  await expect(password).not.toHaveValue('');
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Workspaces' })).toBeVisible();
}

export async function newPage(browser: Browser, baseURL: string | undefined): Promise<Page> {
  const context = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
  return context.newPage();
}

// openWorkspace opens a workspace from its Open button and waits for code-server's workbench.
export async function openWorkspace(page: Page, open: () => Promise<void>): Promise<Page> {
  const [tab] = await Promise.all([page.context().waitForEvent('page'), open()]);
  // The workspace cookie is set through the callback; code-server's workbench then loads.
  await expect(tab.locator('.monaco-workbench')).toBeVisible({ timeout: 2 * 60_000 });
  return tab;
}
