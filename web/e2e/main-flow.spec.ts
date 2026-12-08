import { expect, test, type Browser, type Page } from '@playwright/test';
import { users, type Credentials } from './users';

// The main flow of release 0.1.0 (FP6-F-03): sign in, create a workspace with preview, open it,
// stop and start it, refuse a second user (403), delete it with its data. All status changes are
// awaited on the dashboard without a reload (FP5-F-10).
test.describe.configure({ mode: 'serial' });

const workspace = 'demo';
const startTimeout = 5 * 60_000;

async function signIn(page: Page, user: Credentials): Promise<void> {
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

async function newPage(browser: Browser, baseURL: string | undefined): Promise<Page> {
  const context = await browser.newContext({ baseURL, ignoreHTTPSErrors: true });
  return context.newPage();
}

test('a user manages a workspace; another user cannot enter it', async ({ browser, baseURL }) => {
  const [owner, other] = users();
  if (!owner || !other) throw new Error('the global setup created no users');
  const page = await newPage(browser, baseURL);
  const card = page.getByTestId(`workspace-${workspace}`);
  const phase = card.getByTestId('phase');
  let url = '';

  await test.step('sign in', async () => {
    await signIn(page, owner);
    await expect(page.getByTestId('stream-state')).toHaveText('Live');
    await expect(page.getByTestId('empty')).toBeVisible();
  });

  await test.step('create with preview', async () => {
    await page.getByTestId('new').click();
    const dialog = page.getByTestId('create-dialog');
    await dialog.getByTestId('template-list').getByText('Base', { exact: true }).click();
    await dialog.getByTestId('field-name').locator('input').fill(workspace);
    const host = dialog.getByTestId('host-preview');
    await expect(host).toContainText(`${owner.username}-${workspace}.`);
    url = (await host.locator('code').textContent()) ?? '';
    await dialog.getByTestId('next').click();
    await expect(dialog.getByText('This Workspace resource will be created')).toBeVisible();
    await expect(dialog.locator('.monaco-editor')).toContainText(`name: ${workspace}`);
    await dialog.getByTestId('create').click();
    await expect(dialog).toBeHidden();
    await expect(phase).toHaveText('Running', { timeout: startTimeout });
  });

  await test.step('open', async () => {
    const [tab] = await Promise.all([
      page.context().waitForEvent('page'),
      card.getByTestId('open').click(),
    ]);
    // The workspace cookie is set through the callback; code-server's workbench then loads.
    await expect(tab.locator('.monaco-workbench')).toBeVisible({ timeout: 2 * 60_000 });
    expect(new URL(tab.url()).host).toBe(new URL(url).host);
    await tab.close();
  });

  await test.step('another user gets 403', async () => {
    const intruder = await newPage(browser, baseURL);
    await signIn(intruder, other);
    const response = await intruder.goto(url);
    expect(response?.status()).toBe(403);
    await expect(intruder.getByText('No access')).toBeVisible();
    await intruder.context().close();
  });

  await test.step('stop and start', async () => {
    await card.getByTestId('stop').click();
    await page.getByTestId('confirm').click();
    await expect(phase).toHaveText('Stopped', { timeout: startTimeout });
    await card.getByTestId('start').click();
    await expect(phase).toHaveText('Running', { timeout: startTimeout });
  });

  await test.step('delete with data', async () => {
    await card.getByTestId('more').click();
    await page.locator('.v-overlay--active .v-list-item', { hasText: 'Delete' }).click();
    const dialog = page.getByTestId('delete-dialog');
    await dialog.getByTestId('delete-data').locator('input').check();
    await dialog.getByTestId('confirm-name').locator('input').fill(workspace);
    await dialog.getByTestId('confirm-delete').click();
    await expect(card).toBeHidden({ timeout: startTimeout });
    await expect(page.getByTestId('empty')).toBeVisible();
    await expect(page.getByTestId('volumes')).toBeHidden();
  });

  await page.context().close();
});
