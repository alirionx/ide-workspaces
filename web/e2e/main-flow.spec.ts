import { expect, test } from '@playwright/test';
import { newPage, openWorkspace, signIn, startTimeout } from './helpers';
import { dumpOnFailure, execInWorkspace, userNamespace } from './kube';
import { users } from './users';

// The main flow of release 0.1.0 (FP6-F-03): sign in, create a workspace with preview, open it,
// stop and start it, refuse a second user (403), delete it with its data. All status changes are
// awaited on the dashboard without a reload (FP5-F-10).
test.describe.configure({ mode: 'serial' });
dumpOnFailure();

const workspace = 'demo';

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
    const tab = await openWorkspace(page, () => card.getByTestId('open').click());
    expect(new URL(tab.url()).host).toBe(new URL(url).host);
    await tab.close();
  });

  // FP-10: a server that listens on localhost only, started as a user would in the terminal. The
  // base image has no language toolchain, so the Node.js of code-server runs it.
  let portURL = '';
  await test.step('open a port', async () => {
    const server =
      'require("http").createServer((q, s) => s.end(q.headers.host + q.url)).listen(8000, "localhost")';
    const started = execInWorkspace(
      userNamespace(owner.username),
      workspace,
      `nohup /usr/lib/code-server/lib/node -e '${server}' >/dev/null 2>&1 &`,
    );
    expect(started, started.output).toMatchObject({ code: 0 });

    await card.getByTestId('more').click();
    await page.getByTestId('menu-port').click();
    const dialog = page.getByTestId('port-dialog');
    await dialog.getByTestId('port').locator('input').fill('8000');
    portURL = (await dialog.getByTestId('port-preview').locator('code').textContent()) ?? '';
    const host = `8000-${new URL(url).host}`;
    expect(new URL(portURL).host).toBe(host);
    const [tab] = await Promise.all([
      page.context().waitForEvent('page'),
      dialog.getByTestId('open-port').click(),
    ]);
    await expect(tab.getByText(`${host}/`)).toBeVisible();
    await tab.goto(`${portURL}/docs?x=1`);
    await expect(tab.getByText(`${host}/docs?x=1`)).toBeVisible();
    // The port of code-server itself has no host.
    const refused = await tab.goto(portURL.replace('//8000-', '//8080-'));
    expect(refused?.status()).toBe(403);
    await tab.close();
  });

  await test.step('the label of a first field is not cut off', async () => {
    await card.getByTestId('more').click();
    await page.getByText('Settings', { exact: true }).click();
    const dialog = page.getByTestId('change-dialog');
    const label = dialog.locator('.v-field-label--floating').first();
    await expect(label).toBeVisible();
    const top = (await label.boundingBox())?.y ?? 0;
    const edge = (await dialog.locator('.v-card-text').boundingBox())?.y ?? Infinity;
    expect(top).toBeGreaterThanOrEqual(edge);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });

  await test.step('another user gets 403', async () => {
    const intruder = await newPage(browser, baseURL);
    await signIn(intruder, other);
    for (const target of [url, portURL]) {
      const response = await intruder.goto(target);
      expect(response?.status()).toBe(403);
      await expect(intruder.getByText('No access')).toBeVisible();
    }
    await intruder.context().close();
  });

  await test.step('stop and start', async () => {
    await card.getByTestId('stop').click();
    await page.getByTestId('confirm').click();
    await expect(phase).toHaveText('Stopped', { timeout: startTimeout });
    await card.getByTestId('start').click();
    await expect(phase).toHaveText('Running', { timeout: startTimeout });
  });

  // FP-7: the address of a stopped workspace leads to a page that starts it on a click and opens
  // the requested address in the same tab, with a workspace cookie and without one.
  await test.step('start from the address of the stopped workspace', async () => {
    await card.getByTestId('stop').click();
    await page.getByTestId('confirm').click();
    await expect(phase).toHaveText('Stopped', { timeout: startTimeout });
    const tab = await page.context().newPage();
    await page.context().clearCookies({ domain: new URL(portURL).host });
    await tab.goto(portURL);
    await expect(tab.getByTestId('start-port')).toContainText('port 8000');
    await tab.goto(`${url}/?folder=/home/coder`);
    await expect(tab.getByTestId('start-page')).toContainText(workspace);
    expect(new URL(tab.url()).pathname).toBe(`/start/${owner.username}/${workspace}`);
    await expect(phase).toHaveText('Stopped');
    await tab.getByTestId('start').click();
    await expect(tab.locator('.monaco-workbench')).toBeVisible({ timeout: startTimeout });
    expect(tab.url()).toContain(`${new URL(url).host}/?folder=/home/coder`);
    await tab.close();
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
