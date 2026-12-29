import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h, nextTick, type Component } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { createVuetify } from 'vuetify';
import type { Backup, BackupTarget, BackupTargetState } from '../../api/backups';
import type { User } from '../../api/users';
import { mockRoutes, workspace, type Route } from '../../test/fakes';
import BackupsView from '../../views/BackupsView.vue';
import EditUserDialog from '../users/EditUserDialog.vue';
import ChangeWorkspaceDialog from '../workspaces/ChangeWorkspaceDialog.vue';
import WorkspaceCard from '../workspaces/WorkspaceCard.vue';
import BackupTargetCard from './BackupTargetCard.vue';
import {
  backupInfo,
  bucketRule,
  caRule,
  endpointRule,
  formatSize,
  prefixRule,
  quantityBytes,
  restoreStorage,
  scheduleLabel,
} from './backups';
import { refreshInterval } from './refresh';

vi.mock('../CodeView.vue', () => ({
  __esModule: true,
  default: defineComponent({
    props: { value: { type: String, required: true } },
    setup: (p) => () => h('pre', p.value),
  }),
}));

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);
const input = (id: string) =>
  q(id)?.querySelector<HTMLInputElement | HTMLTextAreaElement>('input, textarea');

async function type(id: string, value: string): Promise<void> {
  const el = input(id);
  if (!el) throw new Error(`no input ${id}`);
  el.value = value;
  el.dispatchEvent(new Event('input'));
  await nextTick();
}

function bodyOf(fetch: ReturnType<typeof mockRoutes>, method: string, url: string): unknown {
  const call = fetch.mock.calls.find(([u, init]) => u === url && init?.method === method);
  return call ? JSON.parse(call[1]?.body as string) : undefined;
}

function open(component: Component, props: Record<string, unknown> = {}) {
  const pinia = createPinia();
  setActivePinia(pinia);
  const page = { template: '<div />' };
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'home', component: page },
      { path: '/account', name: 'account', component: page },
    ],
  });
  return mount(component, {
    attachTo: document.body,
    props,
    global: { plugins: [pinia, router, createVuetify()] },
  });
}

const caCertificate = '-----BEGIN CERTIFICATE-----\nTUlJ\n-----END CERTIFICATE-----';
const targetPath = '/api/me/backup-target';
const target: BackupTarget = {
  endpoint: 'https://s3.example.com',
  bucket: 'backups',
  prefix: 'alice',
  updatedAt: '2026-12-27T03:00:00Z',
  phase: 'Ready',
  checkedAt: '2026-12-27T03:01:00Z',
};
const backup = (name: string, over: Partial<Backup> = {}): Backup => ({
  name,
  workspace: 'gone',
  workspaceExists: false,
  trigger: 'manual',
  phase: 'Completed',
  size: 12 * 1024 ** 3,
  createdAt: '2026-12-27T03:00:00Z',
  deleting: false,
  ...over,
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('backup helpers', () => {
  it.each([
    [0, '0 B'],
    [1536, '1.5 KiB'],
    [12 * 1024 ** 3, '12.0 GiB'],
    [300 * 1024 ** 2, '300 MiB'],
  ])('formats %d bytes as %s', (bytes, want) => expect(formatSize(bytes)).toBe(want));

  it('suggests a home size that fits the backup (FP14-F-10)', () => {
    expect(quantityBytes('1.5Gi')).toBe(1.5 * 1024 ** 3);
    expect(quantityBytes('2G')).toBe(2e9);
    expect(quantityBytes('ten')).toBeNaN();
    expect(restoreStorage(1024 ** 3, '10Gi')).toBe('10Gi');
    expect(restoreStorage(12 * 1024 ** 3, '10Gi')).toBe('15Gi');
  });

  it('describes schedules and the state on the card (FP14-F-07, FP14-F-11)', () => {
    expect(scheduleLabel()).toBe('off');
    expect(scheduleLabel({ frequency: 'daily', hour: 3, weekday: 0 })).toBe(
      'daily after 03:00 UTC',
    );
    expect(scheduleLabel({ frequency: 'weekly', hour: 14, weekday: 1 })).toBe(
      'every Monday after 14:00 UTC',
    );
    expect(backupInfo(workspace('a'))).toBe('');
    expect(backupInfo(workspace('a', { backup: { active: true } }))).toBe(
      'Backup: running or waiting',
    );
    expect(
      backupInfo(workspace('a', { backupSchedule: { frequency: 'daily', hour: 3, weekday: 0 } })),
    ).toBe('Backup: none yet · daily after 03:00 UTC');
  });

  it('checks the target like the server (FP14-F-01)', () => {
    expect(endpointRule('https://s3.example.com:9000/')).toBe(true);
    for (const v of ['http://s3.example.com', 'https://s3.example.com/bucket', '']) {
      expect(endpointRule(v)).not.toBe(true);
    }
    expect(bucketRule('my-bucket')).toBe(true);
    expect(bucketRule('My_Bucket')).not.toBe(true);
    expect(prefixRule('')).toBe(true);
    expect(prefixRule('team/alice')).toBe(true);
    expect(prefixRule('a/../b')).not.toBe(true);
    expect(caRule('')).toBe(true);
    expect(caRule(caCertificate)).toBe(true);
    expect(caRule('my CA')).not.toBe(true);
    expect(caRule(caCertificate.replaceAll('CERTIFICATE', 'PRIVATE KEY'))).toContain('private key');
  });
});

describe('BackupTargetCard (FP14-F-01, FP14-F-02, FP14-F-04)', () => {
  it('sets up a target, shows the password once and follows the check', async () => {
    vi.useFakeTimers();
    const none: BackupTargetState = { enabled: true, target: null };
    const checking: BackupTarget = { ...target, phase: 'Checking', checkedAt: undefined };
    const routes: Record<string, Route> = {
      [`GET ${targetPath}`]: [200, none],
      [`PUT ${targetPath}`]: [200, { enabled: true, target: checking, password: 'GENERATED' }],
    };
    const fetch = mockRoutes(routes);
    open(BackupTargetCard, { username: 'alice' });
    await flushPromises();
    q('add-backup-target')?.click();
    await flushPromises();
    expect(input('field-backup-prefix')?.value).toBe('alice');
    await type('field-backup-endpoint', 'https://s3.example.com');
    await type('field-backup-bucket', 'backups');
    await type('field-backup-access-key', 'AK');
    expect(q('save-backup-target')?.classList).toContain('v-btn--disabled');
    await type('field-backup-secret-key', 'SK');
    await type('field-backup-ca', 'my CA');
    expect(q('save-backup-target')?.classList).toContain('v-btn--disabled');
    await type('field-backup-ca', `${caCertificate}\n`);
    q('save-backup-target')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PUT', targetPath)).toEqual({
      endpoint: 'https://s3.example.com',
      region: '',
      bucket: 'backups',
      prefix: 'alice',
      accessKey: 'AK',
      secretKey: 'SK',
      password: '',
      caCertificate,
    });
    expect(q('backup-password')?.textContent).toBe('GENERATED');
    expect(q('close-password')?.classList).toContain('v-btn--disabled');
    input('password-stored')?.click();
    await flushPromises();
    q('close-password')?.click();
    await flushPromises();
    expect(document.body.textContent).not.toContain('GENERATED');

    expect(q('backup-target-phase')?.textContent).toBe('Checking…');
    routes[`GET ${targetPath}`] = [
      200,
      { enabled: true, target: { ...target, phase: 'Failed', message: 'the secret key is wrong' } },
    ];
    await vi.advanceTimersByTimeAsync(refreshInterval);
    await flushPromises();
    expect(q('backup-target-message')?.textContent).toContain('the secret key is wrong');
    const calls = fetch.mock.calls.length;
    await vi.advanceTimersByTimeAsync(refreshInterval * 3);
    expect(fetch.mock.calls.length).toBe(calls);
  });

  it('keeps the location of a working target and connects a failed one', async () => {
    const routes: Record<string, Route> = {
      [`GET ${targetPath}`]: [200, { enabled: true, target: { ...target, caCertificate } }],
      [`PUT ${targetPath}`]: [200, { enabled: true, target }],
    };
    const fetch = mockRoutes(routes);
    const first = open(BackupTargetCard, { username: 'alice' });
    await flushPromises();
    q('change-backup-target')?.click();
    await flushPromises();
    expect(input('field-backup-bucket')?.disabled).toBe(true);
    expect(q('field-backup-connect')).toBeNull();
    expect(q('backup-target-ca')).not.toBeNull();
    expect(input('field-backup-ca')?.value).toBe(caCertificate);
    expect(input('field-backup-ca')?.disabled).toBe(false);
    expect(q('save-backup-target')?.classList).not.toContain('v-btn--disabled');
    first.unmount();
    document.body.innerHTML = '';

    routes[`GET ${targetPath}`] = [
      200,
      { enabled: true, target: { ...target, phase: 'Failed', message: 'another password' } },
    ];
    open(BackupTargetCard, { username: 'alice' });
    await flushPromises();
    q('change-backup-target')?.click();
    await flushPromises();
    input('field-backup-connect')?.click();
    await flushPromises();
    expect(q('save-backup-target')?.classList).toContain('v-btn--disabled');
    await type('field-backup-password', 'my password');
    q('save-backup-target')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PUT', targetPath)).toMatchObject({
      password: 'my password',
      secretKey: '',
    });
    expect(q('backup-password')).toBeNull();
  });

  it('removes the target only after a confirmation, and shows when backups are off', async () => {
    const fetch = mockRoutes({
      [`GET ${targetPath}`]: [200, { enabled: true, target }],
      [`DELETE ${targetPath}`]: [204],
    });
    const wrapper = open(BackupTargetCard, { username: 'alice' });
    await flushPromises();
    q('remove-backup-target')?.click();
    await flushPromises();
    const deleted = () => fetch.mock.calls.some(([, init]) => init?.method === 'DELETE');
    expect(deleted()).toBe(false);
    q('confirm-remove-target')?.click();
    await flushPromises();
    expect(deleted()).toBe(true);
    wrapper.unmount();
    document.body.innerHTML = '';

    mockRoutes({ [`GET ${targetPath}`]: [200, { enabled: false, target: null }] });
    open(BackupTargetCard, { username: 'alice' });
    await flushPromises();
    expect(q('backups-off')).not.toBeNull();
    expect(q('add-backup-target')).toBeNull();
  });
});

describe('BackupsView (FP14-F-09 to FP14-F-11)', () => {
  const template = {
    name: 'base',
    displayName: 'Base',
    image: 'ghcr.io/org/devbox:2',
    defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
    limits: { cpu: '4', memory: '8Gi', storage: '50Gi' },
    deprecated: false,
  };

  it('lists backups, names what they leave out and restores one into a new workspace', async () => {
    vi.useFakeTimers();
    const preview = { workspace: workspace('gone'), after: 'x' };
    const fetch = mockRoutes({
      'GET /api/backups': [
        200,
        {
          enabled: true,
          target,
          backups: [backup('gone-1'), backup('gone-2', { phase: 'Failed', message: 'timeout' })],
        },
      ],
      'GET /api/templates': [200, [template]],
      'POST /api/workspaces?dryRun=true': [200, preview],
    });
    open(BackupsView);
    await flushPromises();
    expect(q('backup-contents')?.textContent).toContain('Docker images, containers and volumes');
    expect(q('backup-gone-1')?.textContent).toContain('gone (deleted)');
    expect(q('backup-gone-1')?.textContent).toContain('12.0 GiB');
    expect(q('backup-gone-2')?.textContent).toContain('timeout');
    expect(q('backup-gone-2')?.querySelector('[data-testid="restore-backup"]')).toBeNull();

    q('restore-backup')?.click();
    await flushPromises();
    expect(q('restore-source')?.textContent).toContain('gone');
    q('template-list')?.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    expect(input('field-name')?.value).toBe('gone');
    expect(input('field-storage')?.value).toBe('15Gi');
    await vi.advanceTimersByTimeAsync(400);
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/workspaces?dryRun=true')).toMatchObject({
      name: 'gone',
      restoreFrom: 'gone-1',
      adoptVolume: false,
      storage: '15Gi',
    });
  });

  it('deletes a backup after a confirmation', async () => {
    const fetch = mockRoutes({
      'GET /api/backups': [200, { enabled: true, target, backups: [backup('gone-1')] }],
      'DELETE /api/backups/gone-1': [204],
    });
    open(BackupsView);
    await flushPromises();
    q('delete-backup')?.click();
    await flushPromises();
    const deleted = () => fetch.mock.calls.some(([, init]) => init?.method === 'DELETE');
    expect(deleted()).toBe(false);
    q('confirm-delete-backup')?.click();
    await flushPromises();
    expect(deleted()).toBe(true);
  });

  it('leads to the Account page without a target', async () => {
    mockRoutes({ 'GET /api/backups': [200, { enabled: true, target: null, backups: [] }] });
    open(BackupsView);
    await flushPromises();
    expect(q('no-target')?.querySelector('a')?.getAttribute('href')).toBe('/account');
  });
});

describe('backups of a workspace (FP14-F-07, FP14-F-11)', () => {
  it('warns on the card after a failed backup', () => {
    const lastFailureAt = '2026-12-27T03:00:00Z';
    open(WorkspaceCard, {
      workspace: workspace('a', {
        backup: { active: false, lastFailureAt, lastFailureMessage: 'access denied' },
      }),
    });
    expect(q('backup-info')?.textContent).toContain('none yet');
    expect(q('backup-failed')?.textContent).toContain('access denied');
  });

  it('sets a schedule without announcing a restart', async () => {
    const fetch = mockRoutes({
      'GET /api/templates': [200, []],
      'PATCH /api/workspaces/a?dryRun=true': [200, { workspace: workspace('a'), after: 'x' }],
    });
    const wrapper = open(ChangeWorkspaceDialog, {
      modelValue: false,
      workspace: workspace('a'),
      mode: 'backup',
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    expect(q('field-backup-hour')).toBeNull();
    wrapper.findComponent({ name: 'VSelect' }).vm.$emit('update:modelValue', 'weekly');
    await flushPromises();
    expect(q('field-backup-hour')).not.toBeNull();
    expect(q('field-backup-weekday')).not.toBeNull();
    q('review')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/workspaces/a?dryRun=true')).toEqual({
      backupSchedule: { frequency: 'weekly', hour: 3, weekday: 0 },
    });
    expect(q('restart')).toBeNull();
  });
});

describe('EditUserDialog (FP14-F-12)', () => {
  it("shows a user's backups without actions", async () => {
    mockRoutes({
      'GET /api/admin/users/alice/backups': [
        200,
        { enabled: true, target, backups: [backup('gone-1')] },
      ],
    });
    const user: User = {
      username: 'alice',
      role: 'user',
      authType: 'local',
      disabled: false,
      mustChangePassword: false,
      namespaceReady: true,
      createdAt: '2026-12-01T00:00:00Z',
      limits: null,
      effectiveLimits: {},
      used: { workspaces: 0, cpu: '0', memory: '0', storage: '0' },
    };
    const wrapper = open(EditUserDialog, { user, self: false, modelValue: false });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    const section = q('user-backups');
    expect(section?.textContent).toContain('backups/alice');
    expect(section?.textContent).toContain('gone (deleted)');
    expect(section?.querySelector('button')).toBeNull();
  });
});
