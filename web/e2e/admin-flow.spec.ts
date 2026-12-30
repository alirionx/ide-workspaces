import { expect, test } from '@playwright/test';
import { newPage, openWorkspace, signIn, startTimeout } from './helpers';
import { dumpOnFailure, kubectl } from './kube';
import { templateName, users } from './users';

// The administration (FP8-F-10): the chart's templates are read-only; an admin creates a template,
// creates a workspace from it for another user, who sees and opens it; the admin stops and deletes
// it, then deprecates and deletes the template.
test.describe.configure({ mode: 'serial' });
dumpOnFailure();

const workspace = 'byadmin';

test('an admin manages templates and the workspaces of other users', async ({
  browser,
  baseURL,
}) => {
  const [owner, , admin] = users();
  if (!owner || !admin) throw new Error('the global setup created no users');
  const template = templateName();
  const page = await newPage(browser, baseURL);
  const row = page.locator('tr', { has: page.getByTestId(`row-${owner.username}/${workspace}`) });
  const templateRow = page.locator('tr', { has: page.getByTestId(`template-${template}`) });
  let image = '';

  await test.step('sign in as admin; the templates of the chart are read-only', async () => {
    await signIn(page, admin);
    await page.getByRole('link', { name: 'Templates' }).click();
    const base = page.locator('tr', { has: page.getByTestId('template-base') });
    await expect(base).toContainText('Managed by Helm');
    await expect(page.getByTestId('actions-base')).toHaveCount(0);
    image = (await base.locator('code').getAttribute('title')) ?? '';
    expect(image).not.toBe('');
  });

  await test.step('create a template', async () => {
    await page.getByTestId('new-template').click();
    const dialog = page.getByTestId('template-dialog');
    // The dialog focuses the name at the end of its transition; typing before that would move the
    // focus mid-way, so another field's text would land in the name.
    const nameInput = dialog.getByTestId('field-template-name').locator('input');
    await expect(nameInput).toBeFocused();
    await nameInput.fill(template);
    await dialog.getByTestId('field-display-name').locator('input').fill(`E2E ${template}`);
    await dialog.getByTestId('field-image').getByRole('combobox').fill(image);
    await dialog.getByTestId('save-template').click();
    await expect(dialog).toBeHidden();
    await expect(templateRow).toContainText('Active');
  });

  await test.step('create a workspace from it for another user', async () => {
    // The dialog offers only users whose namespace is ready, which takes a moment for a new one.
    kubectl(
      'wait',
      `workspaceuser/${owner.username}`,
      '--for=condition=NamespaceReady',
      '--timeout=2m',
    );
    await page.getByRole('link', { name: 'All workspaces' }).click();
    await expect(page.getByTestId('stream-state')).toHaveText('Live');
    await page.getByTestId('new').click();
    const dialog = page.getByTestId('create-dialog');
    await dialog.getByTestId('field-owner').locator('input').fill(owner.username);
    await page.getByRole('option', { name: owner.username }).click();
    await dialog.getByTestId('template-list').getByText(`E2E ${template}`, { exact: true }).click();
    await dialog.getByTestId('field-name').locator('input').fill(workspace);
    await expect(dialog.getByTestId('host-preview')).toContainText(
      `${owner.username}-${workspace}.`,
    );
    await dialog.getByTestId('next').click();
    await expect(dialog.locator('.monaco-editor')).toContainText(`owner: ${owner.username}`);
    await dialog.getByTestId('create').click();
    await expect(dialog).toBeHidden();
    await expect(row.getByTestId('phase')).toHaveText('Running', { timeout: startTimeout });
  });

  await test.step('the owner sees it on the dashboard and opens it', async () => {
    const ownerPage = await newPage(browser, baseURL);
    await signIn(ownerPage, owner);
    const card = ownerPage.getByTestId(`workspace-${workspace}`);
    await expect(card.getByTestId('phase')).toHaveText('Running');
    const tab = await openWorkspace(ownerPage, () => card.getByTestId('open').click());
    await tab.close();
    await ownerPage.context().close();
  });

  await test.step('stop it and delete it with its data', async () => {
    await row.getByTestId('stop').click();
    await page.getByTestId('confirm').click();
    await expect(row.getByTestId('phase')).toHaveText('Stopped', { timeout: startTimeout });

    await row.getByTestId('more').click();
    await page.locator('.v-overlay--active .v-list-item', { hasText: 'Delete' }).click();
    const dialog = page.getByTestId('delete-dialog');
    await dialog.getByTestId('delete-data').locator('input').check();
    await dialog.getByTestId('confirm-name').locator('input').fill(workspace);
    await dialog.getByTestId('confirm-delete').click();
    await expect(row).toBeHidden({ timeout: startTimeout });
  });

  await test.step('deprecate and delete the template', async () => {
    await page.getByRole('link', { name: 'Templates' }).click();
    await page.getByTestId(`actions-${template}`).click();
    await page.getByTestId('deprecate').click();
    await expect(templateRow).toContainText('Deprecated');
    // Reopening the menu while it still fades out can leave it flickering.
    await expect(page.getByText('Edit', { exact: true })).toBeHidden();

    await page.getByTestId(`actions-${template}`).click();
    await page.getByTestId('delete').click();
    await page.getByTestId('confirm-delete-template').click();
    await expect(templateRow).toBeHidden();
  });

  await page.context().close();
});
