import { expect, test, type Page } from '@playwright/test';
import { newPage, signIn, startTimeout } from './helpers';
import { dumpOnFailure, execInWorkspace, kubectl, userNamespace } from './kube';
import { s3Target } from './s3';
import { users } from './users';

// Backups (FP14-F-14, acceptance criteria of FP-14) against the local S3 server of `make s3-up`: a
// user sets a target, first with a wrong secret key, and sees the encryption password once; backs up
// a running workspace; deletes the workspace with its data; removes the target and connects the
// repository again, first with a wrong password; restores the backup into a new workspace and finds
// the same files, modes and symlinks; and deletes the backup. The workspace reaches neither the S3
// server nor the keys, and no log shows them.
test.describe.configure({ mode: 'serial' });
dumpOnFailure();

const workspace = 'data';
// The check gives up on an unreachable server after 40 seconds; pulling restic comes on top.
const jobTimeout = 3 * 60_000;

// What a home may hold: modes, an executable, symlinks (relative, dangling), an empty directory, odd
// names, a hard link, and the two directories a backup leaves out.
const fillHome = `set -e
cd "$HOME"
mkdir -p tree/empty 'tree/with space' .cache/e2e .local/share/docker/e2e
printf 'secret\\n' > tree/private && chmod 600 tree/private
printf '#!/bin/sh\\necho run\\n' > tree/run.sh && chmod 755 tree/run.sh
head -c 3000000 /dev/urandom > 'tree/with space/random.bin'
printf 'umlaut\\n' > tree/ä.txt
chmod 700 tree/empty
ln -s ../run.sh 'tree/with space/link'
ln -s /does/not/exist tree/dangling
ln tree/run.sh tree/hard.sh
touch -d '2024-02-29T12:00:00Z' tree/private
echo no > .cache/e2e/file
echo no > .local/share/docker/e2e/file`;

// Type, mode, owner, time and target of every entry, and the checksum of every file.
const describeHome = `cd "$HOME/tree" && find . -printf '%y %m %U %T@ %p -> %l\\n' | grep -v '^d' | sort &&
find . -type d -printf '%m %p\\n' | sort && find . -type f -print0 | sort -z | xargs -0 sha256sum`;

test('a user backs up a workspace, loses it and restores it', async ({ browser, baseURL }) => {
  const s3 = s3Target();
  test.skip(!s3, 'no S3 server: run make s3-up, or set E2E_S3_ENDPOINT and the other E2E_S3_*');
  const user = users()[4];
  if (!s3 || !user) throw new Error('the global setup created no users');

  const page = await newPage(browser, baseURL);
  const card = page.getByTestId(`workspace-${workspace}`);
  const targetPhase = page.getByTestId('backup-target-phase');
  let namespace = '';
  let password = '';
  let before = '';

  await test.step('a wrong secret key gives an understandable message', async () => {
    await signIn(page, user);
    namespace = userNamespace(user.username);
    await openAccount(page);
    await page.getByTestId('add-backup-target').click();
    const endpoint = field(page, 'field-backup-endpoint');
    await expect(endpoint).toBeFocused();
    await endpoint.fill(s3.endpoint);
    await field(page, 'field-backup-bucket').fill(s3.bucket);
    await expect(field(page, 'field-backup-prefix')).toHaveValue(user.username);
    await field(page, 'field-backup-region').fill(s3.region);
    await field(page, 'field-backup-access-key').fill(s3.accessKey);
    await field(page, 'field-backup-secret-key').fill('not-the-secret-key');
    await page.getByTestId('save-backup-target').click();

    password = (await page.getByTestId('backup-password').textContent())?.trim() ?? '';
    expect(password.length).toBeGreaterThan(20);
    await page.getByTestId('password-stored').locator('input').check();
    await page.getByTestId('close-password').click();
    await expect(page.getByTestId('backup-password')).toBeHidden();
    await expect(targetPhase).toHaveText('Failed', { timeout: jobTimeout });
    await expect(page.getByTestId('backup-target-message')).toContainText('access denied');
  });

  await test.step('the corrected key works, and the password is not shown again', async () => {
    // The dialog focuses its first field; typing before that would move the focus mid-way.
    await page.getByTestId('change-backup-target').click();
    await expect(field(page, 'field-backup-endpoint')).toBeFocused();
    await field(page, 'field-backup-access-key').fill(s3.accessKey);
    await field(page, 'field-backup-secret-key').fill(s3.secretKey);
    await page.getByTestId('save-backup-target').click();
    await expect(targetPhase).toHaveText('Ready', { timeout: jobTimeout });
    await expect(page.getByTestId('backup-password')).toBeHidden();
    const body = await (await page.request.get('/api/me/backup-target')).text();
    for (const secret of [password, s3.secretKey]) expect(body.includes(secret)).toBe(false);
  });

  await test.step('the user creates a workspace and files in it', async () => {
    await page.getByRole('link', { name: 'Workspaces', exact: true }).click();
    await page.getByTestId('new').click();
    const dialog = page.getByTestId('create-dialog');
    await dialog.getByTestId('template-list').locator('.v-list-item').first().click();
    await dialog.getByTestId('field-name').locator('input').fill(workspace);
    await dialog.getByTestId('next').click();
    await dialog.getByTestId('create').click();
    await expect(card.getByTestId('phase')).toHaveText('Running', { timeout: startTimeout });
    let r = execInWorkspace(namespace, workspace, fillHome);
    expect(r.code, r.output).toBe(0);
    r = execInWorkspace(namespace, workspace, describeHome);
    expect(r.code, r.output).toBe(0);
    before = r.output;
  });

  await test.step('the workspace reaches neither the S3 server nor the keys', async () => {
    if (s3.local) {
      const r = execInWorkspace(namespace, workspace, `curl -sk --max-time 5 ${s3.endpoint}/`);
      expect(r.code, 'the workspace reached the private S3 server').not.toBe(0);
    }
    const pods = kubectl(
      '-n',
      namespace,
      'get',
      'pods',
      '-l',
      `ide.appscape.xyz/workspace`,
      '-o',
      'yaml',
    );
    expect(pods.includes('ws-backup-credentials')).toBe(false);
  });

  await test.step('a backup runs while the workspace keeps running', async () => {
    const pod = () =>
      kubectl(
        '-n',
        namespace,
        'get',
        'pods',
        '-l',
        `ide.appscape.xyz/workspace=${workspace}`,
        '-o',
        'jsonpath={.items[*].metadata.uid} {.items[*].status.containerStatuses[*].restartCount}',
      );
    const running = pod();
    await card.getByTestId('more').click();
    await page.getByTestId('backup-now').click();
    await expect(card.getByTestId('backup-info')).toContainText('Backup: last', {
      timeout: jobTimeout,
    });
    await expect(card.getByTestId('phase')).toHaveText('Running');
    expect(pod()).toBe(running);
    await page.getByTestId('nav-backups').click();
    await expect(page.getByTestId('backups').getByTestId('backup-phase')).toHaveText('Completed');
    await expect(page.getByTestId('backup-contents')).toContainText('Docker images');
  });

  await test.step('the workspace is deleted with its data', async () => {
    await page.getByRole('link', { name: 'Workspaces', exact: true }).click();
    await card.getByTestId('more').click();
    await page.locator('.v-overlay--active .v-list-item', { hasText: 'Delete' }).click();
    const dialog = page.getByTestId('delete-dialog');
    await dialog.getByTestId('delete-data').locator('input').check();
    await dialog.getByTestId('confirm-name').locator('input').fill(workspace);
    await dialog.getByTestId('confirm-delete').click();
    await expect(card).toBeHidden({ timeout: startTimeout });
  });

  await test.step('removing the target empties the list, a wrong password is refused', async () => {
    await openAccount(page);
    await page.getByTestId('remove-backup-target').click();
    await page.getByTestId('confirm-remove-target').click();
    await expect(page.getByTestId('backup-target-none')).toBeVisible();
    await expect
      .poll(() => kubectl('-n', namespace, 'get', 'workspacebackups', '-o', 'name'), {
        timeout: jobTimeout,
      })
      .toBe('');

    await page.getByTestId('add-backup-target').click();
    const endpoint = field(page, 'field-backup-endpoint');
    await expect(endpoint).toBeFocused();
    await endpoint.fill(s3.endpoint);
    await field(page, 'field-backup-bucket').fill(s3.bucket);
    await field(page, 'field-backup-region').fill(s3.region);
    await field(page, 'field-backup-access-key').fill(s3.accessKey);
    await field(page, 'field-backup-secret-key').fill(s3.secretKey);
    await page.getByTestId('field-backup-connect').locator('input').check();
    await field(page, 'field-backup-password').fill('not-the-password');
    await page.getByTestId('save-backup-target').click();
    await expect(targetPhase).toHaveText('Failed', { timeout: jobTimeout });
    await expect(page.getByTestId('backup-target-message')).toContainText('another password');
  });

  await test.step('with its password the repository is connected again', async () => {
    await page.getByTestId('change-backup-target').click();
    await expect(field(page, 'field-backup-endpoint')).toBeFocused();
    await page.getByTestId('field-backup-connect').locator('input').check();
    await field(page, 'field-backup-password').fill(password);
    await page.getByTestId('save-backup-target').click();
    await expect(targetPhase).toHaveText('Ready', { timeout: jobTimeout });
    await page.getByTestId('nav-backups').click();
    await expect(page.getByTestId('backups')).toContainText(`${workspace} (deleted)`);
  });

  await test.step('the backup is restored into a new workspace', async () => {
    await page.getByTestId('restore-backup').click();
    const dialog = page.getByTestId('create-dialog');
    await dialog.getByTestId('template-list').locator('.v-list-item').first().click();
    await expect(dialog.getByTestId('field-name').locator('input')).toHaveValue(workspace);
    await dialog.getByTestId('next').click();
    await expect(dialog.locator('.monaco-editor')).toContainText('restoreFrom:');
    await dialog.getByTestId('create').click();
    await expect(card.getByTestId('phase')).toHaveText('Running', { timeout: startTimeout });
    let r = execInWorkspace(namespace, workspace, describeHome);
    expect(r.code, r.output).toBe(0);
    expect(r.output).toBe(before);
    r = execInWorkspace(
      namespace,
      workspace,
      'cd "$HOME"; test ! -e .cache/e2e && test ! -e .local/share/docker/e2e && test -w . && test "$(tree/run.sh)" = run',
    );
    expect(r.code, r.output).toBe(0);
  });

  await test.step('deleting the backup removes it from the list', async () => {
    await page.getByTestId('nav-backups').click();
    await page.getByTestId('delete-backup').click();
    await page.getByTestId('confirm-delete-backup').click();
    await expect(page.getByTestId('no-backups')).toBeVisible({ timeout: jobTimeout });
  });

  await test.step('no log shows the password or the secret key', async () => {
    for (const component of ['operator', 'webui']) {
      const logs = kubectl(
        '-n',
        'ide-workspaces-system',
        'logs',
        '--tail=-1',
        '--since=20m',
        '-l',
        `app.kubernetes.io/component=${component}`,
      );
      expect(logs).not.toBe('');
      for (const secret of [password, s3.secretKey]) {
        expect(logs.includes(secret), `the log of ${component} shows a secret`).toBe(false);
      }
    }
  });

  await page.context().close();
});

function field(page: Page, id: string) {
  return page.getByTestId(id).locator('input');
}

async function openAccount(page: Page): Promise<void> {
  await page.getByTestId('user-menu').click();
  await page.getByTestId('nav-account').click();
}
