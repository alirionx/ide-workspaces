import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Component } from 'vue';
import { createVuetify } from 'vuetify';
import type { LimitsInfo } from '../../api/limits';
import { setEventStreamFactory } from '../../stores/workspaces';
import { FakeStream, mockRoutes, workspace } from '../../test/fakes';
import WorkspacesView from '../../views/WorkspacesView.vue';
import ChangeWorkspaceDialog from '../workspaces/ChangeWorkspaceDialog.vue';
import CreateWorkspaceDialog from '../workspaces/CreateWorkspaceDialog.vue';
import LimitFields from './LimitFields.vue';
import {
  belowUse,
  formatBytes,
  fromForm,
  leftText,
  parseQuantity,
  podAmounts,
  quantityRule,
  sizeRule,
  validForm,
  shortages,
  toForm,
  useRows,
  workspacesRule,
} from './limits';

const info: LimitsInfo = {
  limits: { workspaces: 3, cpu: '4', storage: '50Gi' },
  used: { workspaces: 2, cpu: '3500m', memory: '6Gi', storage: '45Gi' },
  retainedStorage: '10Gi',
};
const template = {
  name: 'base',
  displayName: 'Base',
  image: 'ghcr.io/org/devbox:2',
  defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
  limits: { cpu: '4', memory: '8Gi', storage: '50Gi' },
  deprecated: false,
};

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('limits (FP9-F-12, FP9-F-13)', () => {
  it('reads and writes quantities', () => {
    expect(parseQuantity('500m')).toBe(0.5);
    expect(parseQuantity('4Gi')).toBe(4 * 2 ** 30);
    expect(parseQuantity('1.5')).toBe(1.5);
    for (const bad of ['', 'x', '4gi', '-1', '1 Gi']) expect(parseQuantity(bad)).toBeNull();
    expect(formatBytes(1536 * 2 ** 20)).toBe('1.5Gi');
    expect(formatBytes(0)).toBe('0');
  });

  it('lists the use of the limits only', () => {
    expect(useRows(info).map((r) => `${r.title} ${r.used}/${r.limit}`)).toEqual([
      'Workspaces 2/3',
      'CPU 3.5/4',
      'Storage 45Gi/50Gi',
    ]);
    expect(useRows(info)[2]?.retained).toBe('10Gi');
    expect(useRows(info, true)).toHaveLength(4);
    expect(useRows({ ...info, limits: {} })).toEqual([]);
    expect(belowUse({ workspaces: 0, cpu: '8' }, info.used)).toEqual([
      'Workspaces: 2 in use, limit 0',
    ]);
  });

  it('names what is left and what is short', () => {
    expect(leftText(info)).toBe('1 workspace · 0.5 CPU · 5Gi storage');
    expect(leftText(info, { cpu: 1 })).toContain('1.5 CPU');
    expect(shortages(info, { workspaces: 1, cpu: 0.5, memory: 1e12, storage: 0 })).toEqual([]);
    const short = shortages(info, { workspaces: 2, cpu: 1, storage: 10 * 2 ** 30 });
    expect(short).toHaveLength(3);
    expect(short[0]).toContain('delete one first');
    expect(short[1]).toContain('1 needed, 0.5 left of 4. Choose less, or stop another workspace');
    expect(short[2]).toContain('retained volume');
    // Nobody can stop another workspace while none runs.
    const idle = { ...info, used: { ...info.used, cpu: '0' } };
    expect(shortages(idle, { cpu: 5 })[0]).toMatch(/Choose less\.$/);
    // The workspace gives back what it uses itself.
    expect(shortages(info, { cpu: 1.5 }, { cpu: 1 })).toEqual([]);
    expect(podAmounts({ cpu: '1', memory: '2Gi' }, { cpu: '500m', memory: '1Gi' })).toEqual({
      cpu: 1.5,
      memory: 3 * 2 ** 30,
    });
  });

  it('converts the form and checks its fields', () => {
    expect(fromForm(toForm({ workspaces: 0, memory: '1Gi' }))).toEqual({
      workspaces: 0,
      memory: '1Gi',
    });
    expect(fromForm(toForm({}))).toEqual({});
    expect(workspacesRule('')).toBe(true);
    expect(workspacesRule('1000')).toBe(true);
    for (const bad of ['1001', '-1', '1.5', 'x']) expect(workspacesRule(bad)).not.toBe(true);
    expect(quantityRule('8')('')).toBe(true);
    expect(quantityRule('8', true)('')).not.toBe(true);
    expect(quantityRule('8')('0')).not.toBe(true);
    // A forgotten unit would be a limit of a few bytes.
    expect(sizeRule('16Gi')('10')).toBe('Add a unit, e.g. 10Gi; 10 alone means bytes');
    for (const bad of ['0', '100Ki', '10m', 'x']) expect(sizeRule('16Gi')(bad)).not.toBe(true);
    for (const good of ['', '1Mi', '16Gi', '10G']) expect(sizeRule('16Gi')(good)).toBe(true);
    expect(validForm(toForm({ cpu: '10', memory: '10Gi' }))).toBe(true);
    expect(validForm(toForm({ storage: '24' }))).toBe(false);
  });
});

describe('limits in the views', () => {
  let stream: FakeStream;
  beforeEach(() => setEventStreamFactory(() => (stream = new FakeStream())));

  function open(component: Component, props: Record<string, unknown> = {}) {
    const pinia = createPinia();
    setActivePinia(pinia);
    return mount(component, {
      attachTo: document.body,
      props,
      global: { plugins: [pinia, createVuetify()] },
    });
  }

  it('explains a stored value without a unit before anything is typed', async () => {
    const wrapper = open(LimitFields, { modelValue: toForm({ cpu: '4', storage: '24' }) });
    await flushPromises();
    expect(wrapper.get('[data-testid="limit-storage"]').text()).toContain('Add a unit, e.g. 24Gi');
    expect(wrapper.get('[data-testid="limit-memory"]').text()).toContain('Default: unlimited');
  });

  it('shows the use, reads it again after a change and a refused start on the card', async () => {
    const fetch = mockRoutes({
      'GET /api/me/limits': [200, info],
      'GET /api/templates': [200, [template]],
      'GET /api/volumes': [200, []],
      'PATCH /api/workspaces/a': [409, { error: 'the CPU limit is 4', code: 'limit_exceeded' }],
    });
    const reads = () => fetch.mock.calls.filter(([u]) => u === '/api/me/limits').length;
    const wrapper = open(WorkspacesView);
    await flushPromises();
    expect(wrapper.get('[data-testid="use-storage"]').text()).toContain('10Gi of it in retained');
    expect(wrapper.find('[data-testid="use-memory"]').exists()).toBe(false);

    const stopped = workspace('a', { running: false, phase: 'Stopped' });
    stream.emit('snapshot', [stopped]);
    await flushPromises();
    const before = reads();
    // A new status alone changes no use.
    stream.emit('upsert', { ...stopped, conditions: [] });
    await flushPromises();
    expect(reads()).toBe(before);

    await wrapper.get('[data-testid="start"]').trigger('click');
    await flushPromises();
    expect(wrapper.get('[data-testid="refused"]').text()).toContain(
      'Cannot start it: the CPU limit is 4',
    );
    expect(wrapper.find('[data-testid="error"]').exists()).toBe(false);

    stream.emit('upsert', { ...stopped, running: true });
    await flushPromises();
    expect(reads()).toBe(before + 2);
  });

  it('shows nothing without limits', async () => {
    mockRoutes({ 'GET /api/me/limits': [200, { ...info, limits: {} }] });
    const wrapper = open(WorkspacesView);
    await flushPromises();
    expect(wrapper.find('[data-testid="limits-use"]').exists()).toBe(false);
  });

  it('names the limit in the create wizard before the server is asked', async () => {
    mockRoutes({
      'GET /api/me/limits': [200, info],
      'GET /api/templates': [200, [template]],
    });
    const wrapper = open(CreateWorkspaceDialog, { modelValue: false });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    expect(q('limits-left')?.textContent).toContain('your limits: 1 workspace');
    expect(q('limits-short')).toBeNull();
    q('template-list')?.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    expect(q('limits-short')?.textContent).toContain('Not enough CPU: 1 needed, 0.5 left');
    expect(q('limits-short')?.textContent).toContain('Not enough storage');
  });

  it('checks a change against the limits of the owner', async () => {
    mockRoutes({
      'GET /api/admin/users/alice/limits': [200, info],
      'GET /api/templates': [200, [template]],
    });
    const wrapper = open(ChangeWorkspaceDialog, {
      modelValue: false,
      mode: 'resources',
      owner: 'alice',
      workspace: workspace('a'),
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    expect(q('limits-left')?.textContent).toContain('the limits of alice');
    expect(q('limits-left')?.textContent).toContain('1.5 CPU');
    expect(q('limits-short')).toBeNull();
    const cpu = q('field-cpu')?.querySelector('input') as HTMLInputElement;
    cpu.value = '2';
    cpu.dispatchEvent(new Event('input'));
    await flushPromises();
    expect(q('limits-short')?.textContent).toContain('2 needed, 1.5 left of 4');
  });
});
