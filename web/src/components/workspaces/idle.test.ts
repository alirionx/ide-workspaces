import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h, type Component } from 'vue';
import { createVuetify } from 'vuetify';
import { useAuthStore } from '../../stores/auth';
import { mockRoutes, workspace } from '../../test/fakes';
import TemplateDialog from '../templates/TemplateDialog.vue';
import ChangeWorkspaceDialog from './ChangeWorkspaceDialog.vue';
import CreateWorkspaceDialog from './CreateWorkspaceDialog.vue';
import WorkspaceCard from './WorkspaceCard.vue';
import { idleChoice, idleHint, idleInfo, idleMinutesRule, idleOptions, idleTime } from './idle';

// The idle shutdown in the SPA (FP7-F-13, FP7-F-14).

vi.mock('../CodeView.vue', () => ({
  __esModule: true,
  default: defineComponent({ setup: () => () => h('pre') }),
}));

const base = {
  name: 'base',
  displayName: 'Base',
  image: 'ghcr.io/org/devbox:2',
  defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
  limits: { cpu: '4', memory: '8Gi', storage: '50Gi' },
  deprecated: false,
};
const bounded = { ...base, idleTimeout: { defaultMinutes: 60, maxMinutes: 120 } };

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

function bodyOf(fetch: ReturnType<typeof mockRoutes>, method: string, url: string): unknown {
  const call = fetch.mock.calls.find(([u, init]) => u === url && init?.method === method);
  return call ? JSON.parse(call[1]?.body as string) : undefined;
}

async function open(component: Component, props: Record<string, unknown>) {
  const pinia = createPinia();
  setActivePinia(pinia);
  useAuthStore().setMe({
    username: 'alice',
    role: 'admin',
    authType: 'local',
    mustChangePassword: false,
    csrfToken: 'csrf',
  });
  const wrapper = mount(component, {
    attachTo: document.body,
    props: { modelValue: false, ...props },
    global: { plugins: [pinia, createVuetify()] },
  });
  await wrapper.setProps({ modelValue: true });
  await flushPromises();
  return wrapper;
}

async function type(id: string, value: string): Promise<void> {
  const input = q(id)?.querySelector('input');
  if (!input) throw new Error(`no field ${id}`);
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await flushPromises();
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('times without use', () => {
  it.each([
    [5, '5 minutes'],
    [60, '1 hour'],
    [90, '90 minutes'],
    [480, '8 hours'],
    [1440, '1 day'],
    [10080, '7 days'],
  ])('names %i minutes', (minutes, want) => {
    expect(idleTime(minutes)).toBe(want);
  });

  it('offers never and the presets without a maximum', () => {
    expect(idleOptions(0).map((o) => o.title)).toEqual([
      'Never',
      '30 minutes',
      '1 hour',
      '2 hours',
      '4 hours',
      '8 hours',
      '1 day',
    ]);
  });

  it('keeps a value that is no preset', () => {
    expect(idleOptions(45).map((o) => o.value)).toEqual([0, 30, 45, 60, 120, 240, 480, 1440]);
  });

  it('stays within the maximum of the template and has no never then', () => {
    expect(idleOptions(600, { defaultMinutes: 45, maxMinutes: 100 }).map((o) => o.value)).toEqual([
      30, 45, 60, 100,
    ]);
  });

  it.each([
    [0, undefined, 0],
    [60, undefined, 60],
    [0, { defaultMinutes: 60 }, 0],
    [0, { defaultMinutes: 60, maxMinutes: 120 }, 120],
    [600, { defaultMinutes: 60, maxMinutes: 120 }, 120],
    [30, { defaultMinutes: 60, maxMinutes: 120 }, 30],
  ])('starts the settings of %i with %j at %i', (own, template, want) => {
    expect(idleChoice(own, template)).toBe(want);
  });

  it('names the default and the maximum in the hint', () => {
    expect(idleHint()).toContain('Default: never.');
    expect(idleHint(bounded.idleTimeout)).toContain('Default: 1 hour, from the template.');
    expect(idleHint(bounded.idleTimeout)).toContain('at most 2 hours');
  });

  it.each([
    ['', true],
    ['5', true],
    ['10080', true],
    ['4', false],
    ['10081', false],
    ['1.5', false],
    ['x', false],
  ])('checks the minutes %j of a template', (text, ok) => {
    expect(idleMinutesRule(text) === true).toBe(ok);
  });
});

describe('the state on card and table (FP7-F-14)', () => {
  const stoppedAt = '2026-12-29T10:00:00Z';

  it('shows the time that applies, the stop and an unknown use', () => {
    expect(idleInfo(workspace('box'))).toBe('');
    expect(idleInfo(workspace('box', { idle: { timeoutMinutes: 60 } }))).toBe(
      'Stops after 1 hour without use',
    );
    const stopped = workspace('box', {
      running: false,
      phase: 'Stopped',
      idle: { timeoutMinutes: 30, stoppedAt, stoppedAfterMinutes: 60 },
    });
    expect(idleInfo(stopped)).toBe(
      `Stopped on ${new Date(stoppedAt).toLocaleString()} after 1 hour without use`,
    );
    expect(idleInfo({ ...stopped, deleting: true })).toBe('');

    const card = mount(WorkspaceCard, {
      props: {
        workspace: workspace('box', { idle: { timeoutMinutes: 60, message: 'use is unknown' } }),
      },
      global: { plugins: [createVuetify()] },
    });
    expect(card.get('[data-testid="idle-info"]').text()).toBe('Stops after 1 hour without use');
    expect(card.get('[data-testid="idle-unknown"]').text()).toBe('use is unknown');
  });
});

describe('dialogs (FP7-F-13)', () => {
  it("starts the wizard with the template's default", async () => {
    vi.useFakeTimers();
    const fetch = mockRoutes({
      'GET /api/templates': [200, [bounded]],
      'POST /api/workspaces?dryRun=true': [200, { workspace: workspace('web'), after: 'x' }],
    });
    await open(CreateWorkspaceDialog, {});
    q('template-list')?.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    expect(q('field-idle')?.textContent).toContain('1 hour');
    await type('field-name', 'web');
    await vi.advanceTimersByTimeAsync(400);
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/workspaces?dryRun=true')).toMatchObject({
      idleTimeoutMinutes: 60,
    });
  });

  it('changes the time without announcing a restart', async () => {
    const fetch = mockRoutes({
      'GET /api/templates': [200, [bounded]],
      'PATCH /api/workspaces/box?dryRun=true': [
        200,
        { workspace: workspace('box'), before: 'a', after: 'b' },
      ],
    });
    await open(ChangeWorkspaceDialog, {
      workspace: workspace('box', { idleTimeoutMinutes: 600 }),
      mode: 'settings',
    });
    // The workspace's own time is above the maximum: the form starts with the maximum.
    expect(q('field-idle')?.textContent).toContain('2 hours');
    q('review')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/workspaces/box?dryRun=true')).toEqual({
      gitRepo: '',
      idleTimeoutMinutes: 120,
    });
    expect(q('apply')).not.toBeNull();
    expect(q('restart')).toBeNull();
  });

  it('sets, checks and removes the times of a template', async () => {
    const template = {
      ...bounded,
      env: [],
      managedByHelm: false,
      workspaces: 0,
      createdAt: '2026-12-07T09:00:00Z',
    };
    const fetch = mockRoutes({
      'GET /api/image-repositories': [200, []],
      'PATCH /api/admin/templates/base': [200, template],
    });
    const save = () => q('save-template') as HTMLButtonElement | null;
    await open(TemplateDialog, { template });
    await type('field-idle-max', '30');
    expect(save()?.disabled).toBe(true); // below the default
    await type('field-idle-default', '');
    expect(save()?.disabled).toBe(true); // a maximum needs a default
    await type('field-idle-default', '15');
    expect(save()?.disabled).toBe(false);
    save()?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/admin/templates/base')).toMatchObject({
      idleTimeout: { defaultMinutes: 15, maxMinutes: 30 },
    });
  });

  it('removes the times of a template with empty fields', async () => {
    const template = {
      ...bounded,
      env: [],
      managedByHelm: false,
      workspaces: 0,
      createdAt: '2026-12-07T09:00:00Z',
    };
    const fetch = mockRoutes({ 'PATCH /api/admin/templates/base': [200, template] });
    await open(TemplateDialog, { template });
    await type('field-idle-default', '');
    await type('field-idle-max', '');
    q('save-template')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/admin/templates/base')).toMatchObject({
      idleTimeout: null,
    });
  });
});
