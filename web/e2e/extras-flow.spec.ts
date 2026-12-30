import { expect, test } from '@playwright/test';
import { newPage, signIn, startTimeout } from './helpers';
import { dumpOnFailure, execInWorkspace, kubectl, userNamespace } from './kube';
import { dockerTemplateName, users } from './users';

// The developer extras (FP12-F-10): an admin enables Docker in a template; a user sets a dotfiles
// repository on the Account page and creates a workspace of that template. In the workspace,
// docker run, docker build, a published port and docker compose work, and images and volumes
// survive a restart, while the container ide stays UID 1000 without capabilities, inner containers
// reach the internet but not the API server or the web UI, and -v /:/host and --privileged stay
// inside the sidecar. The dotfiles repository cannot be cloned (.invalid never resolves), which
// must not block the start; the dotfiles script itself is tested against local repositories in
// internal/builder. Git credentials stored on the Account page reach the containers ide, not the
// Docker sidecar, and deleting them empties the file in the running workspace (FP13-F-08); clone
// and push with them are tested against a local Git server in internal/builder. Deleting the
// workspace returns the namespace to Pod Security restricted.
test.describe.configure({ mode: 'serial' });
dumpOnFailure();

const workspace = 'docker';
const dotfiles = 'https://dotfiles.invalid/dotfiles.git';
// A small image from Google's mirror of Docker Hub, which has no pull limits; Docker Hub limits
// anonymous pulls, and Amazon's public registry refused GitHub's shared runners ("Data limit
// exceeded").
const busybox = 'mirror.gcr.io/library/busybox:1.37';
const enforceLabel = 'pod-security\\.kubernetes\\.io/enforce';
// Git credentials of a host that never resolves; the token is a test value, not a credential.
const gitHost = 'git.e2e.invalid';
const gitToken = `e2e-token-${Math.random().toString(36).slice(2, 10)}`;
// git credential fill as Git asks the helper; without credentials it fails instead of prompting.
const fill = (host: string) =>
  `printf 'protocol=https\\nhost=${host}\\n\\n' | GIT_TERMINAL_PROMPT=0 git credential fill`;

test('a user runs Docker in a workspace and gets the dotfiles step', async ({
  browser,
  baseURL,
}) => {
  const [, , admin, user] = users();
  if (!admin || !user) throw new Error('the global setup created no users');
  const template = dockerTemplateName();
  const display = `E2E Docker ${template}`;
  const page = await newPage(browser, baseURL);
  const card = page.getByTestId(`workspace-${workspace}`);
  let namespace = '';
  const run = (script: string) => execInWorkspace(namespace, workspace, script);
  const enforced = () =>
    kubectl('get', 'namespace', namespace, '-o', `jsonpath={.metadata.labels.${enforceLabel}}`);

  await test.step('an admin creates a template with Docker', async () => {
    const adminPage = await newPage(browser, baseURL);
    await signIn(adminPage, admin);
    await adminPage.getByRole('link', { name: 'Templates' }).click();
    const base = adminPage.locator('tr', { has: adminPage.getByTestId('template-base') });
    const image = (await base.locator('code').getAttribute('title')) ?? '';
    expect(image).not.toBe('');

    await adminPage.getByTestId('new-template').click();
    const dialog = adminPage.getByTestId('template-dialog');
    // The dialog focuses the name at the end of its transition; typing before that would move the
    // focus mid-way, so another field's text would land in the name.
    const nameInput = dialog.getByTestId('field-template-name').locator('input');
    await expect(nameInput).toBeFocused();
    await nameInput.fill(template);
    await dialog.getByTestId('field-display-name').locator('input').fill(display);
    await dialog.getByTestId('field-image').getByRole('combobox').fill(image);
    // Small enough for the four cores of a CI runner, next to the other tests' workspaces.
    await dialog.getByTestId('field-default-cpu').locator('input').fill('500m');
    await dialog.getByTestId('field-docker').locator('input').check();
    await dialog.getByTestId('field-docker-cpu').locator('input').fill('500m');
    await dialog.getByTestId('field-docker-memory').locator('input').fill('2Gi');
    await dialog.getByTestId('save-template').click();
    await expect(dialog).toBeHidden();
    const row = adminPage.locator('tr', { has: adminPage.getByTestId(`template-${template}`) });
    await expect(row.getByTestId('docker')).toBeVisible();
    await adminPage.context().close();
  });

  await test.step('the user sets a dotfiles repository on the Account page', async () => {
    await signIn(page, user);
    namespace = userNamespace(user.username);
    expect(namespace).not.toBe('');
    await page.getByTestId('user-menu').click();
    await page.getByTestId('nav-account').click();
    await page.getByTestId('field-dotfiles').locator('input').fill(dotfiles);
    await page.getByTestId('save-dotfiles').click();
    await expect(page.getByTestId('saved')).toBeVisible();
  });

  await test.step('the user stores Git credentials on the Account page', async () => {
    await page.getByTestId('add-git-credential').click();
    const host = page.getByTestId('field-git-host').locator('input');
    await expect(host).toBeFocused();
    await host.fill(gitHost);
    await page.getByTestId('field-git-username').locator('input').fill('e2e');
    await page.getByTestId('field-git-token').locator('input').fill(gitToken);
    await page.getByTestId('save-git-credential').click();
    await expect(page.getByTestId(`git-credential-${gitHost}`)).toContainText('e2e');
    await expect(page.locator('body')).not.toContainText(gitToken);
  });

  await test.step('the user creates a workspace of the Docker template', async () => {
    await page.getByRole('link', { name: 'Workspaces', exact: true }).click();
    await expect(page.getByTestId('stream-state')).toHaveText('Live');
    await page.getByTestId('new').click();
    const dialog = page.getByTestId('create-dialog');
    await dialog.getByTestId('template-list').getByText(display, { exact: true }).click();
    await dialog.getByTestId('field-name').locator('input').fill(workspace);
    await expect(dialog.getByTestId('docker-hint')).toBeVisible();
    await expect(dialog.getByTestId('field-dotfiles').locator('input')).toHaveValue(dotfiles);
    await dialog.getByTestId('next').click();
    await expect(dialog.locator('.monaco-editor')).toContainText('dotfilesRepo:');
    await dialog.getByTestId('create').click();
    await expect(dialog).toBeHidden();
    await expect(card.getByTestId('phase')).toHaveText('Running', { timeout: startTimeout });
    expect(enforced()).toBe('privileged');
  });

  await test.step('the container ide runs unchanged', async () => {
    const r = run('id -u; grep CapEff /proc/self/status');
    expect(r.code, r.output).toBe(0);
    expect(r.output).toContain('1000');
    expect(r.output).toMatch(/CapEff:\s+0{16}/);
  });

  await test.step('dockerd maps the inner UIDs 0-65534 into the pod', async () => {
    const r = execInWorkspace(namespace, workspace, 'cat /proc/$(pidof dockerd)/uid_map', 'docker');
    expect(r.code, r.output).toBe(0);
    const map = r.output
      .trim()
      .split('\n')
      .map((l) => l.trim().split(/\s+/).join(' '));
    expect(map).toEqual(['0 1000 1', '1 1001 64535', '64536 1 999']);
  });

  await test.step('docker run and docker build work', async () => {
    // busybox has files of nobody (65534), which need the second sub-UID range.
    let r = run(`docker run --rm ${busybox} sh -c 'echo hello-from-docker; stat -c %u /home'`);
    expect(r.code, r.output).toBe(0);
    expect(r.output).toContain('hello-from-docker\n65534');

    r = run(
      `d=$(mktemp -d) && printf 'FROM ${busybox}\\nRUN echo built > /built\\n' > "$d/Dockerfile" && ` +
        `docker build -q -t e2e-build "$d" >/dev/null && docker run --rm e2e-build cat /built`,
    );
    expect(r.code, r.output).toBe(0);
    expect(r.output).toContain('built');
  });

  await test.step('a published port answers in the workspace, docker compose works', async () => {
    let r = run(
      `docker run -d --rm --name e2e-web -p 18080:8080 ${busybox} sh -c ` +
        `'mkdir /www && echo published > /www/index.html && httpd -f -p 8080 -h /www' >/dev/null && ` +
        'for i in $(seq 30); do curl -fsS http://127.0.0.1:18080/ && break; sleep 1; done; ' +
        'docker rm -f e2e-web >/dev/null',
    );
    expect(r.code, r.output).toBe(0);
    expect(r.output).toContain('published');

    r = run(
      `d=$(mktemp -d) && printf 'services:\n  hello:\n    image: ${busybox}\n    command: echo hello-from-compose\n' > "$d/compose.yaml" && ` +
        'docker compose -f "$d/compose.yaml" run --rm hello',
    );
    expect(r.code, r.output).toBe(0);
    expect(r.output).toContain('hello-from-compose');
  });

  await test.step('images and volumes survive a restart of the workspace', async () => {
    let r = run('docker volume create e2e-volume');
    expect(r.code, r.output).toBe(0);
    await card.getByTestId('stop').click();
    await page.getByTestId('confirm').click();
    await expect(card.getByTestId('phase')).toHaveText('Stopped', { timeout: startTimeout });
    await card.getByTestId('start').click();
    await expect(card.getByTestId('phase')).toHaveText('Running', { timeout: startTimeout });
    r = run('docker image inspect --format ok e2e-build && docker volume inspect e2e-volume');
    expect(r.code, r.output).toBe(0);
  });

  await test.step('-v /:/host and --privileged stay inside the sidecar', async () => {
    // The root of the sidecar (Alpine), not the one of the node (Debian on kind).
    let r = run(`docker run --rm -v /:/host ${busybox} cat /host/etc/os-release`);
    expect(r.code, r.output).toBe(0);
    expect(r.output).toContain('Alpine');
    // Even a privileged container's root is the unprivileged UID 1000 of the pod. A privileged
    // container needs a writable sysfs, which rootlesskit gets only where the kernel allows it
    // (WSL 6.18 does, GitHub's runners with 7.0 do not, ADR-0020); a refusal keeps it inside too.
    const sysfs = execInWorkspace(
      namespace,
      workspace,
      'uname -r; grep " /sys " /proc/$(pgrep -x dockerd | head -1)/mountinfo',
      'docker',
    );
    console.log(`kernel and sysfs of the Docker daemon:\n${sysfs.output}`);
    r = run(`docker run --rm --privileged ${busybox} head -1 /proc/self/uid_map`);
    if (r.code === 0) {
      expect(r.output.trim().split(/\s+/).join(' ')).toBe('0 1000 1');
    } else {
      expect(r.output).toContain('error mounting "sysfs" to rootfs at "/sys"');
    }
  });

  await test.step('inner containers reach the internet, not the API server or web UI', async () => {
    const ip = (...args: string[]) =>
      kubectl('get', 'service', ...args, '-o', 'jsonpath={.items[*].spec.clusterIP}');
    const apiServer = ip('-n', 'default', '--field-selector=metadata.name=kubernetes');
    const webUI = ip('-A', '-l', 'app.kubernetes.io/component=webui');
    expect(apiServer).not.toBe('');
    expect(webUI).not.toBe('');
    const probe = (host: string, port: number) =>
      run(`docker run --rm ${busybox} nc -z -w 5 ${host} ${port}`);
    let r = probe('1.1.1.1', 443);
    expect(r.code, r.output).toBe(0);
    r = probe(apiServer, 443);
    expect(r.code, `the API server ${apiServer} answered: ${r.output}`).not.toBe(0);
    r = probe(webUI, 80);
    expect(r.code, `the web UI ${webUI} answered: ${r.output}`).not.toBe(0);
  });

  await test.step('Git finds the credentials in ide, the Docker sidecar has none', async () => {
    let r = run(fill(gitHost));
    expect(r.code, r.output).toBe(0);
    expect(r.output).toContain('username=e2e');
    expect(r.output).toContain(`password=${gitToken}`);
    r = run(fill('other.e2e.invalid'));
    expect(r.code).not.toBe(0);
    expect(r.output).not.toContain(gitToken);
    r = execInWorkspace(namespace, workspace, 'test ! -e /var/run/ide-workspaces/git', 'docker');
    expect(r.code, r.output).toBe(0);
  });

  await test.step('deleting the credentials empties them in the running workspace', async () => {
    await page.getByRole('link', { name: 'Workspaces', exact: true }).click();
    await page.getByTestId('user-menu').click();
    await page.getByTestId('nav-account').click();
    await page.getByTestId(`delete-${gitHost}`).click();
    await expect(page.getByTestId('git-credentials-none')).toBeVisible();
    // The kubelet updates a mounted Secret within about a minute.
    await expect
      .poll(() => run(fill(gitHost)).output.includes(gitToken), { timeout: 3 * 60_000 })
      .toBe(false);
    await page.getByRole('link', { name: 'Workspaces', exact: true }).click();
  });

  await test.step('the unreachable dotfiles repository did not block the start', async () => {
    const r = run('cat "$HOME/.dotfiles.log"; test ! -e "$HOME/.dotfiles"');
    expect(r.code, r.output).toBe(0);
    expect(r.output).toContain(`cloning ${dotfiles} failed`);
  });

  await test.step('deleting the workspace returns the namespace to restricted', async () => {
    await card.getByTestId('more').click();
    await page.locator('.v-overlay--active .v-list-item', { hasText: 'Delete' }).click();
    const dialog = page.getByTestId('delete-dialog');
    await dialog.getByTestId('delete-data').locator('input').check();
    await dialog.getByTestId('confirm-name').locator('input').fill(workspace);
    await dialog.getByTestId('confirm-delete').click();
    await expect(card).toBeHidden({ timeout: startTimeout });
    await expect.poll(enforced, { timeout: 60_000 }).toBe('restricted');
  });

  await page.context().close();
});
