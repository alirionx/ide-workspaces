import { expect, type Browser, type Page } from '@playwright/test';
import type { Credentials } from './users';

// Shared steps of the end-to-end tests.

// Creating and starting a workspace pulls nothing in kind, but takes a while in CI.
export const startTimeout = 5 * 60_000;

export async function signIn(page: Page, user: Credentials): Promise<void> {
  await page.goto('/login');
  const username = page.getByLabel('Username');
  const password = page.getByLabel('Password', { exact: true });
  // The page focuses the username on mount; typing before that would move the focus mid-way.
  await expect(username).toBeFocused();
  for (let attempt = 1; ; attempt++) {
    await username.fill(user.username);
    await password.fill(user.password);
    // Compared here, never with toHaveValue: a failing expectation prints the field's value, and
    // a password typed into the wrong field would end up in the CI log.
    const typed = [await username.inputValue(), await password.inputValue()];
    if (typed[0] === user.username && typed[1] === user.password) break;
    if (attempt === 3) throw new Error('the sign-in form did not keep the typed credentials');
  }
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
