import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h, type Component } from 'vue';
import { createVuetify } from 'vuetify';
import { useAuthStore } from '../../stores/auth';
import { mockRoutes, workspace } from '../../test/fakes';
import ChangeWorkspaceDialog from './ChangeWorkspaceDialog.vue';
import CreateWorkspaceDialog from './CreateWorkspaceDialog.vue';
import DiagnosticsDialog from './DiagnosticsDialog.vue';
import WorkspaceCard from './WorkspaceCard.vue';

// Docker inside workspaces and dotfiles in the SPA (FP12-F-02, FP12-F-06 to FP12-F-08).

vi.mock('../CodeView.vue', () => ({
  __esModule: true,
  default: defineComponent({
    props: { value: { type: String, required: true } },
    setup: (p) => () => h('pre', { 'data-testid': 'code' }, p.value),
  }),
}));

const docker = { cpu: '2', memory: '4Gi' };
const base = {
  name: 'base',
  displayName: 'Base',
  image: 'ghcr.io/org/devbox:2',
  defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
  limits: { cpu: '4', memory: '8Gi', storage: '50Gi' },
  deprecated: false,
};
const dock = { ...base, name: 'dock', displayName: 'Docker', docker };
const dotfiles = 'https://github.com/alice/dotfiles.git';

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);
const input = (id: string) => q(id)?.querySelector('input');

function bodyOf(fetch: ReturnType<typeof mockRoutes>, method: string, url: string): unknown {
  const call = fetch.mock.calls.find(([u, init]) => u === url && init?.method === method);
  return call ? JSON.parse(call[1]?.body as string) : undefined;
}

function open(component: Component, props: Record<string, unknown>) {
  const pinia = createPinia();
  setActivePinia(pinia);
  useAuthStore().setMe({
    username: 'alice',
    role: 'user',
    authType: 'local',
    mustChangePassword: false,
    dotfilesRepo: dotfiles,
    csrfToken: 'csrf',
  });
  return mount(component, {
    attachTo: document.body,
    props: { modelValue: false, ...props },
    global: { plugins: [pinia, createVuetify()] },
  });
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('CreateWorkspaceDialog with Docker and dotfiles (FP12-F-06, FP12-F-08)', () => {
  it('prefills the own dotfiles, points out Docker and sends the dotfiles', async () => {
    vi.useFakeTimers();
    const fetch = mockRoutes({
      'GET /api/templates': [200, [base, dock]],
      'POST /api/workspaces?dryRun=true': [200, { workspace: workspace('web'), after: 'x' }],
    });
    const wrapper = open(CreateWorkspaceDialog, {});
    await wrapper.setProps({ modelValue: true });
    await flushPromises();

    const items = q('template-list')?.querySelectorAll<HTMLElement>('.v-list-item');
    expect(items?.[0]?.querySelector('[data-testid="template-docker"]')).toBeNull();
    expect(items?.[1]?.querySelector('[data-testid="template-docker"]')).not.toBeNull();
    items?.[1]?.click();
    await flushPromises();

    expect(q('docker-hint')?.textContent).toContain('2 CPU and 4Gi memory');
    expect(input('field-dotfiles')?.value).toBe(dotfiles);
    const name = input('field-name');
    if (!name) throw new Error('no name field');
    name.value = 'web';
    name.dispatchEvent(new Event('input'));
    await vi.advanceTimersByTimeAsync(400);
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/workspaces?dryRun=true')).toMatchObject({
      template: 'dock',
      dotfilesRepo: dotfiles,
    });
  });

  it('prefills the dotfiles of the user an admin creates for', async () => {
    mockRoutes({
      'GET /api/templates': [200, [base]],
      'GET /api/users/bob': [200, { username: 'bob', dotfilesRepo: 'https://git.test/bob.git' }],
    });
    const wrapper = open(CreateWorkspaceDialog, { owner: 'bob' });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    q('template-list')?.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    expect(input('field-dotfiles')?.value).toBe('https://git.test/bob.git');
    expect(q('docker-hint')).toBeNull();
  });
});

describe('ChangeWorkspaceDialog with Docker (FP12-F-02)', () => {
  it('shows that a switch turns Docker off and how to free the space', async () => {
    mockRoutes({
      'GET /api/templates': [200, [base, dock]],
      'GET /api/workspaces/box': [200, workspace('box', { template: 'dock', docker })],
    });
    const wrapper = open(ChangeWorkspaceDialog, {
      workspace: workspace('box', { template: 'dock', docker }),
      mode: 'template',
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    expect(q('docker-change')).toBeNull();
    wrapper.findComponent({ name: 'VSelect' }).vm.$emit('update:modelValue', 'base');
    await flushPromises();
    expect(q('docker-change')?.textContent).toContain('Docker with 2 CPU · 4Gi → no Docker');
    expect(q('docker-change')?.textContent).toContain('docker system prune');
  });

  it('offers an update that only changes Docker', async () => {
    const fetch = mockRoutes({
      'GET /api/templates': [200, [dock]],
      'PATCH /api/workspaces/box?dryRun=true': [200, { workspace: workspace('box'), after: 'x' }],
    });
    const ws = workspace('box', {
      template: 'dock',
      docker: { cpu: '1', memory: '4Gi' },
      updateAvailable: true,
    });
    const wrapper = open(ChangeWorkspaceDialog, { workspace: ws, mode: 'image' });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    expect(q('change-dialog')?.textContent).not.toContain('Image:');
    expect(q('docker-change')?.textContent).toContain(
      'Docker with 1 CPU · 4Gi → Docker with 2 CPU',
    );
    q('review')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/workspaces/box?dryRun=true')).toEqual({
      image: dock.image,
    });
  });

  it('shows the applied dotfiles read-only in the settings', async () => {
    mockRoutes({ 'GET /api/templates': [200, [base]] });
    const wrapper = open(ChangeWorkspaceDialog, {
      workspace: workspace('backend', { dotfilesRepo: dotfiles }),
      mode: 'settings',
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    expect(input('field-dotfiles')?.value).toBe(dotfiles);
    expect(input('field-dotfiles')?.readOnly).toBe(true);
  });
});

describe('Docker on the card and in the diagnostics (FP12-F-06)', () => {
  it('shows the Docker resources on the card', () => {
    open(WorkspaceCard, { workspace: workspace('box', { docker }) });
    expect(q('docker')?.textContent).toBe('Docker with 2 CPU · 4Gi');
  });

  it('names the sidecar in the logs', async () => {
    mockRoutes({
      'GET /api/workspaces/box/diagnostics': [
        200,
        {
          events: [],
          logs: [
            { pod: 'p', container: 'dotfiles', init: true, log: 'linked' },
            { pod: 'p', container: 'docker', init: true, log: 'API listen on' },
            { pod: 'p', container: 'ide', init: false, log: 'HTTP server listening' },
          ],
        },
      ],
    });
    const wrapper = open(DiagnosticsDialog, { workspace: workspace('box') });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    const titles = [...document.body.querySelectorAll('.v-expansion-panel-title')].map((e) =>
      e.textContent?.trim(),
    );
    expect(titles).toEqual(['Dotfiles · dotfiles', 'Docker daemon · docker', 'code-server · ide']);
  });
});
