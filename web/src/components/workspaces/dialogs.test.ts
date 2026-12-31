import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h, nextTick, type Component } from 'vue';
import { createVuetify } from 'vuetify';
import { mockRoutes, workspace } from '../../test/fakes';
import ChangeWorkspaceDialog from './ChangeWorkspaceDialog.vue';
import CreateWorkspaceDialog from './CreateWorkspaceDialog.vue';
import DeleteWorkspaceDialog from './DeleteWorkspaceDialog.vue';

// Monaco needs a real browser; the stub shows what it would display.
vi.mock('../CodeView.vue', () => ({
  __esModule: true,
  default: defineComponent({
    props: {
      value: { type: String, required: true },
      original: { type: String, default: undefined },
    },
    setup: (p) => () => h('pre', { 'data-testid': 'code' }, `${p.original ?? ''}=>${p.value}`),
  }),
}));

const base = {
  name: 'base',
  displayName: 'Base',
  image: 'ghcr.io/org/devbox:2',
  defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
  limits: { cpu: '4', memory: '8Gi', storage: '50Gi' },
  deprecated: false,
};

const q = <T extends HTMLElement = HTMLElement>(id: string) =>
  document.body.querySelector<T>(`[data-testid="${id}"]`);

async function type(id: string, value: string): Promise<void> {
  const input = q(id)?.querySelector('input');
  if (!input) throw new Error(`no input ${id}`);
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await nextTick();
}

function open(component: Component, props: Record<string, unknown>) {
  const wrapper = mount(component, {
    attachTo: document.body,
    props: { modelValue: false, ...props },
    global: { plugins: [createPinia(), createVuetify()] },
  });
  return wrapper;
}

function bodyOf(fetch: ReturnType<typeof mockRoutes>, method: string, url: string): unknown {
  const call = fetch.mock.calls.find(([u, init]) => u === url && init?.method === method);
  return call ? JSON.parse(call[1]?.body as string) : undefined;
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('CreateWorkspaceDialog (FP5-F-03, FP5-F-09)', () => {
  it('checks the name through a dry run, shows the host and creates', async () => {
    vi.useFakeTimers();
    const preview = {
      workspace: workspace('web'),
      after: 'kind: Workspace\nname: web',
    };
    const fetch = mockRoutes({
      'GET /api/templates': [200, [base]],
      'POST /api/workspaces?dryRun=true': [200, preview],
      'POST /api/workspaces': [201, workspace('web')],
    });
    const wrapper = open(CreateWorkspaceDialog, {});
    await wrapper.setProps({ modelValue: true });
    await flushPromises();

    q('template-list')?.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    await type('field-name', 'web');
    expect(fetch).not.toHaveBeenCalledWith('/api/workspaces?dryRun=true', expect.anything());
    await vi.advanceTimersByTimeAsync(400);
    await flushPromises();

    expect(bodyOf(fetch, 'POST', '/api/workspaces?dryRun=true')).toMatchObject({
      name: 'web',
      template: 'base',
      cpu: '1',
      memory: '2Gi',
      storage: '10Gi',
    });
    expect(q('host-preview')?.textContent).toContain('https://alice-web.ide.test');

    q('next')?.click();
    await flushPromises();
    expect(q('code')?.textContent).toContain('kind: Workspace');
    q('create')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/workspaces')).toMatchObject({
      name: 'web',
      adoptVolume: false,
    });
    expect(wrapper.emitted('created')).toHaveLength(1);
  });

  it('shows a refused value and offers a retained volume', async () => {
    vi.useFakeTimers();
    mockRoutes({
      'GET /api/templates': [200, [base]],
      'POST /api/workspaces?dryRun=true': [
        422,
        { error: 'cpu 9 exceeds the limit 4 of the template base', code: 'invalid' },
      ],
    });
    const wrapper = open(CreateWorkspaceDialog, { reuse: 'old' });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    q('template-list')?.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    await vi.advanceTimersByTimeAsync(400);
    await flushPromises();
    expect(q('preview-error')?.textContent).toContain('exceeds the limit');
    expect(q('next')?.classList).toContain('v-btn--disabled');
  });
});

describe('CreateWorkspaceDialog for admins (FP8-F-04, FP8-F-09)', () => {
  const user = (username: string, over: Record<string, unknown> = {}) => ({
    username,
    role: 'user',
    authType: 'local',
    disabled: false,
    mustChangePassword: false,
    namespaceReady: true,
    createdAt: '2026-12-01T10:00:00Z',
    ...over,
  });

  it('creates for the chosen owner and hides deprecated templates', async () => {
    vi.useFakeTimers();
    const fetch = mockRoutes({
      'GET /api/templates': [
        200,
        [{ ...base, name: 'old', displayName: 'Old', deprecated: true }, base],
      ],
      'GET /api/users': [
        200,
        [user('bob'), user('eve', { disabled: true }), user('new', { namespaceReady: false })],
      ],
      'POST /api/admin/users/bob/workspaces?dryRun=true': [
        200,
        { workspace: workspace('web', { owner: 'bob' }), after: 'owner: bob' },
      ],
      'POST /api/admin/users/bob/workspaces': [201, workspace('web', { owner: 'bob' })],
    });
    const wrapper = open(CreateWorkspaceDialog, { chooseOwner: true });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();

    const items = q('template-list')?.querySelectorAll<HTMLElement>('.v-list-item') ?? [];
    expect([...items].map((i) => i.textContent)).toEqual([expect.stringContaining('Base')]);
    // No template before an owner is chosen.
    expect(items[0]?.classList).toContain('v-list-item--disabled');

    const owner = wrapper.findComponent({ name: 'VAutocomplete' });
    expect(owner.props('items')).toEqual(['bob']);
    owner.vm.$emit('update:modelValue', 'bob');
    await flushPromises();
    q('template-list')?.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    await type('field-name', 'web');
    await vi.advanceTimersByTimeAsync(400);
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/admin/users/bob/workspaces?dryRun=true')).toMatchObject({
      name: 'web',
      template: 'base',
    });

    q('next')?.click();
    await flushPromises();
    q('create')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/admin/users/bob/workspaces')).toMatchObject({ name: 'web' });
    expect(wrapper.emitted('created')?.[0]).toEqual([expect.objectContaining({ owner: 'bob' })]);
  });
});

describe('ChangeWorkspaceDialog (FP5-F-05, FP5-F-06)', () => {
  it('reviews the diff, warns about the restart and applies', async () => {
    const fetch = mockRoutes({
      'GET /api/templates': [200, [base]],
      'GET /api/workspaces/backend': [200, { ...workspace('backend'), storageExpandable: false }],
      'PATCH /api/workspaces/backend?dryRun=true': [
        200,
        { workspace: workspace('backend'), before: 'cpu: "1"', after: 'cpu: "2"' },
      ],
      'PATCH /api/workspaces/backend': [200, workspace('backend')],
    });
    const wrapper = open(ChangeWorkspaceDialog, {
      workspace: workspace('backend'),
      mode: 'settings',
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();

    expect(q('field-storage')?.textContent).toContain('does not allow growing');
    expect(q<HTMLButtonElement>('review')?.disabled).toBe(true); // nothing changed yet
    await type('field-cpu', '2');
    q('review')?.click();
    await flushPromises();
    expect(q('code')?.textContent).toBe('cpu: "1"=>cpu: "2"');
    expect(q('restart')).not.toBeNull();

    q('apply')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/workspaces/backend')).toEqual({
      cpu: '2',
      memory: '2Gi',
      storage: '10Gi',
    });
    expect(wrapper.emitted('changed')).toHaveLength(1);
  });

  it('changes other settings when the template is gone (FP5-F-07)', async () => {
    const fetch = mockRoutes({
      'GET /api/templates': [200, []],
      'GET /api/workspaces/backend': [200, workspace('backend')],
      'PATCH /api/workspaces/backend?dryRun=true': [
        200,
        { workspace: workspace('backend'), before: 'a', after: 'b' },
      ],
    });
    const wrapper = open(ChangeWorkspaceDialog, {
      workspace: workspace('backend'),
      mode: 'settings',
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    expect(q('template-gone')).not.toBeNull();
    await type('field-git-repo', 'https://github.com/acme/app');
    q('review')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/workspaces/backend?dryRun=true')).toEqual({
      gitRepo: 'https://github.com/acme/app',
    });
  });
});

describe('DeleteWorkspaceDialog (FP5-F-09)', () => {
  it('needs the name to delete the data', async () => {
    const fetch = mockRoutes({ 'DELETE /api/workspaces/backend?deleteData=true': [204] });
    const wrapper = open(DeleteWorkspaceDialog, { workspace: workspace('backend') });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();

    q('delete-data')?.querySelector('input')?.click();
    await flushPromises();
    expect(q('confirm-delete')?.classList).toContain('v-btn--disabled');
    await type('confirm-name', 'backend');
    q('confirm-delete')?.click();
    await flushPromises();
    expect(fetch).toHaveBeenCalledWith(
      '/api/workspaces/backend?deleteData=true',
      expect.anything(),
    );
    expect(wrapper.emitted('deleted')?.[0]).toEqual(['backend', true]);
  });
});
