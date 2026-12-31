import { expect, test, type Page } from '@playwright/test';
import { newPage, signIn } from './helpers';
import { kubectl } from './kube';
import { adoptUser, removeUser, users } from './users';

// OIDC in the UI (FP17-F-19): an admin sets up Dex (`make dex-provider`) on the Settings page, a user
// signs up through it, and turning it off signs the user out, while local users stay. The setting
// reaches every user of the cluster, so this flow runs only with E2E_OIDC=1.
test.skip(
  process.env.E2E_OIDC !== '1',
  'set E2E_OIDC=1: this flow changes the sign-in of the cluster',
);
test.describe.configure({ mode: 'serial' });

const systemNamespace = 'ide-workspaces-system';
const settingsName = ['platformsettings', 'default'];
let signedUp = '';
let changing = false;

function secretValue(namespace: string, name: string, key: string): string {
  const jsonpath = `jsonpath={.data.${key.replace('.', '\\.')}}`;
  const value = kubectl('-n', namespace, 'get', 'secret', name, '-o', jsonpath);
  return Buffer.from(value, 'base64').toString();
}

const oidcSettings = () =>
  kubectl('get', ...settingsName, '--ignore-not-found', '-o', 'jsonpath={.spec.oidc}');

// Also after a failure: back to the Helm value, and no user left.
test.afterAll(() => {
  if (changing && oidcSettings() !== '') {
    kubectl('patch', ...settingsName, '--type=merge', '-p', '{"spec":{"oidc":null}}');
  }
  if (signedUp) removeUser(signedUp);
});

test('an admin sets up single sign-on, a user signs up and is signed out when it is turned off', async ({
  browser,
  baseURL,
}) => {
  const [, , admin] = users();
  if (!admin || !baseURL) throw new Error('the global setup created no users');
  if (oidcSettings() !== '')
    throw new Error('OIDC was changed in the UI of this cluster; reset it first');
  const adminPage = await newPage(browser, baseURL);
  const page = await newPage(browser, baseURL);
  const card = adminPage.getByTestId('setting-oidc');
  const field = (id: string) => card.getByTestId(`oidc-${id}`).locator('input');
  const button = (on: Page) => on.getByTestId('oidc-login');

  await test.step('the test explains an untrusted certificate, then the settings are saved', async () => {
    await signIn(adminPage, admin);
    await adminPage.getByTestId('nav-settings').click();
    // The tab is in the address and stays after a reload.
    await adminPage.getByTestId('tab-sso').click();
    await expect(field('redirect-uri')).toHaveValue(`${baseURL}/auth/oidc/callback`);
    await field('enabled').check();
    await field('issuer').fill(`${baseURL}/dex`);
    await card.getByTestId('oidc-test').click();
    await expect(card.getByTestId('oidc-test-result')).toContainText('enter its CA certificate');
    await card
      .getByTestId('oidc-ca')
      .locator('textarea:not([readonly])')
      .fill(secretValue('cert-manager', 'ide-workspaces-local-ca', 'ca.crt'));
    await card.getByTestId('oidc-test').click();
    await expect(card.getByTestId('oidc-test-result')).toContainText('PKCE with S256: supported');

    await field('client-id').fill('ide-workspaces');
    await field('client-secret').fill(secretValue(systemNamespace, 'dex-client', 'client-secret'));
    await field('name').fill('E2E Dex');
    await expect(card.getByTestId('oidc-unrestricted')).toBeVisible();
    await field('domains').fill('example.org');
    await field('domains').press('Enter');
    await expect(card.getByTestId('oidc-unrestricted')).toHaveCount(0);
    await card.getByTestId('save').click();
    const preview = adminPage.getByTestId('oidc-preview');
    await expect(preview).toContainText('E2E Dex');
    await expect(preview).toContainText('replaced');
    changing = true;
    await preview.getByTestId('oidc-confirm').click();
    await expect(card.getByTestId('oidc-saved')).toBeVisible();
    await expect(card.getByTestId('source')).toHaveText('Changed here');
  });

  await test.step('a user signs up through Dex', async () => {
    await expect
      .poll(async () => {
        await page.goto('/login');
        await expect(page.getByLabel('Username')).toBeVisible();
        return button(page).isVisible();
      })
      .toBe(true);
    await expect(button(page)).toContainText('E2E Dex');
    await button(page).click();
    await page.locator('input[name=login]').fill('bob@example.org');
    await page
      .locator('input[name=password]')
      .fill(secretValue(systemNamespace, 'dex-test-users', 'bob'));
    await page.locator('button[type=submit]').click();
    const username = page.getByLabel('Username');
    await expect(username).not.toHaveValue('');
    const name = `${admin.username.slice(0, -1)}o`;
    await username.fill(name);
    await page.getByRole('button', { name: 'Continue' }).click();
    await expect(page.getByRole('heading', { name: 'Workspaces' })).toBeVisible();
    adoptUser(name);
    signedUp = name;
  });

  await test.step('turning it off names the user and signs them out', async () => {
    await adminPage.reload();
    await field('enabled').uncheck();
    await card.getByTestId('save').click();
    await expect(adminPage.getByTestId('oidc-signed-out')).toContainText(signedUp);
    await adminPage.getByTestId('oidc-confirm').click();
    await expect(field('enabled')).not.toBeChecked();
    await expect.poll(async () => (await page.request.get('/api/me')).status()).toBe(401);
    await page.goto('/');
    await expect(page.getByLabel('Username')).toBeVisible();
    await expect(button(page)).toHaveCount(0);
  });

  await test.step('the local admin stays signed in and resets to the Helm value', async () => {
    await adminPage.reload();
    await card.getByTestId('reset').click();
    await adminPage.getByTestId('oidc-confirm').click();
    await expect(card.getByTestId('source')).toHaveText('From the Helm values');
    expect(oidcSettings()).toBe('');
  });

  await adminPage.context().close();
  await page.context().close();
});
