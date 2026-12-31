import { expect, test, type Page } from '@playwright/test';
import { newPage, signIn, startTimeout } from './helpers';
import { dumpOnFailure, kubectl, userNamespace } from './kube';
import { users } from './users';

// Limits per user (FP9-F-16): an admin gives a user own limits, room for two workspaces of which one
// can run. The user sees the use, cannot start the second one while the first runs, and can after
// stopping it; a third workspace is refused. The ResourceQuotas of the namespace count the same. The
// Settings page is only opened: a change there would reach every user of the cluster.
test.describe.configure({ mode: 'serial' });
dumpOnFailure();

async function openWizard(page: Page, name: string) {
  await page.getByTestId('new').first().click();
  const dialog = page.getByTestId('create-dialog');
  await dialog.getByTestId('template-list').locator('.v-list-item').first().click();
  await dialog.getByTestId('field-name').locator('input').fill(name);
  await dialog.getByTestId('field-cpu').locator('input').fill('500m');
  await dialog.getByTestId('field-memory').locator('input').fill('1Gi');
  return dialog;
}

test('a user works within the limits an admin sets', async ({ browser, baseURL }) => {
  const [, , admin, , , user] = users();
  if (!admin || !user) throw new Error('the global setup created no users');
  const page = await newPage(browser, baseURL);
  const card = (name: string) => page.getByTestId(`workspace-${name}`);
  const phase = (name: string) => card(name).getByTestId('phase');
  const namespace = userNamespace(user.username);
  const quota = (name: string, path: string) =>
    kubectl('-n', namespace, 'get', 'resourcequota', name, '-o', `jsonpath={.status.${path}}`);

  await test.step('an admin sets own limits; the settings are for admins only', async () => {
    const adminPage = await newPage(browser, baseURL);
    await signIn(adminPage, admin);
    await adminPage.getByTestId('nav-settings').click();
    await adminPage.getByTestId('tab-networks').click();
    await expect(adminPage.getByTestId('setting-networks')).toContainText('always blocked');
    await adminPage.getByTestId('tab-sso').click();
    await expect(adminPage.getByTestId('setting-oidc')).toBeVisible();

    await adminPage.getByRole('link', { name: 'Users', exact: true }).first().click();
    await adminPage.getByRole('button', { name: `Actions for ${user.username}` }).click();
    await adminPage.locator('.v-overlay--active .v-list-item', { hasText: 'Edit' }).click();
    await adminPage.getByTestId('limits-own').locator('input').check();
    await adminPage.getByTestId('limit-workspaces').locator('input').fill('2');
    // "4" alone has no unit. The fields start empty: hack/e2e-users sets no limits.
    const memory = adminPage.getByTestId('limit-memory');
    await memory.locator('input').fill('4');
    await expect(memory).toContainText('Add a unit, e.g. 4Gi');
    await expect(adminPage.getByRole('button', { name: 'Save' })).toBeDisabled();
    await memory.locator('input').fill('');
    await adminPage.getByTestId('limit-storage').locator('input').fill('');
    await adminPage.getByTestId('limit-cpu').locator('input').fill('700m');
    await adminPage.getByRole('button', { name: 'Save' }).click();
    await expect(adminPage.getByTestId(`use-${user.username}`)).toContainText('Workspaces 0 of 2');
    await adminPage.context().close();
    await expect.poll(() => quota('workspace-running', 'hard.requests\\.cpu')).toBe('700m');
  });

  await test.step('the user sees the limits and creates the first workspace', async () => {
    await signIn(page, user);
    await expect(page.getByTestId('nav-settings')).toHaveCount(0);
    await expect(page.getByTestId('use-cpu')).toContainText('0 of 0.7');
    const dialog = await openWizard(page, 'one');
    await expect(dialog.getByTestId('limits-left')).toContainText('2 workspaces · 0.7 CPU');
    await expect(dialog.getByTestId('limits-short')).toHaveCount(0);
    await dialog.getByTestId('next').click();
    await dialog.getByTestId('create').click();
    await expect(phase('one')).toHaveText('Running', { timeout: startTimeout });
    await expect(page.getByTestId('use-cpu')).toContainText('0.5 of 0.7');
    // Kubernetes counts the same as the web UI.
    await expect.poll(() => quota('workspace-running', 'used.requests\\.cpu')).toBe('500m');
  });

  await test.step('a second one is refused while the first runs, and works after a stop', async () => {
    const dialog = await openWizard(page, 'two');
    await expect(dialog.getByTestId('limits-short')).toContainText('stop another workspace');
    await expect(dialog.getByTestId('next')).toBeDisabled();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();

    await card('one').getByTestId('stop').click();
    await page.getByTestId('confirm').click();
    await expect(phase('one')).toHaveText('Stopped', { timeout: startTimeout });

    const again = await openWizard(page, 'two');
    await again.getByTestId('next').click();
    await again.getByTestId('create').click();
    await expect(phase('two')).toHaveText('Running', { timeout: startTimeout });
  });

  await test.step('a refused start says why on the card; stopping makes room', async () => {
    await card('one').getByTestId('start').click();
    await expect(card('one').getByTestId('refused')).toContainText('the CPU limit is 700m');
    await expect(phase('one')).toHaveText('Stopped');

    await card('two').getByTestId('stop').click();
    await page.getByTestId('confirm').click();
    await expect(phase('two')).toHaveText('Stopped', { timeout: startTimeout });
    await card('one').getByTestId('start').click();
    await expect(phase('one')).toHaveText('Running', { timeout: startTimeout });
    await expect(card('one').getByTestId('refused')).toHaveCount(0);
  });

  await test.step('a third workspace is refused', async () => {
    await expect(page.getByTestId('use-workspaces')).toContainText('2 of 2');
    await page.getByTestId('new').click();
    await expect(page.getByTestId('create-dialog').getByTestId('limits-short')).toContainText(
      'The limit of 2 workspaces is reached',
    );
    expect(quota('workspace-limits', 'used.count/workspaces\\.ide\\.appscape\\.xyz')).toBe('2');
  });

  await page.context().close();
});
