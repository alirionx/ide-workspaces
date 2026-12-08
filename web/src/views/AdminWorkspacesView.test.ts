import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import { setEventStreamFactory } from '../stores/workspaces';
import { FakeStream, mockRoutes, workspace } from '../test/fakes';
import AdminWorkspacesView from './AdminWorkspacesView.vue';

const template = {
  name: 'base',
  displayName: 'Base',
  image: 'ghcr.io/org/devbox:2',
  defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
  limits: { cpu: '4', memory: '8Gi', storage: '50Gi' },
  deprecated: false,
};

function byTestId(id: string): HTMLElement {
  const el = document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);
  if (!el) throw new Error(`no element ${id}`);
  return el;
}

describe('AdminWorkspacesView (FP8-F-02, FP8-F-03, FP8-F-05)', () => {
  let stream: FakeStream;
  let url: string;

  beforeEach(() => {
    setEventStreamFactory((u) => {
      url = u;
      return (stream = new FakeStream());
    });
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.innerHTML = '';
  });

  function mountView() {
    return mount(AdminWorkspacesView, {
      attachTo: document.body,
      global: { plugins: [createPinia(), createVuetify()] },
    });
  }

  const rows = (wrapper: ReturnType<typeof mountView>) =>
    wrapper.findAll('[data-testid^="row-"]').map((r) => r.attributes('data-testid'));

  it('shows the workspaces of all users live and filters them', async () => {
    mockRoutes({
      'GET /api/templates': [200, [template]],
      'GET /api/admin/users/bob/volumes': [200, [{ name: 'old', size: '5Gi' }]],
    });
    const wrapper = mountView();
    await flushPromises();
    expect(url).toBe('/api/admin/events');

    stream.emit('snapshot', [
      workspace('api'),
      workspace('web', {
        owner: 'bob',
        phase: 'Stopped',
        running: false,
        templateDeprecated: true,
      }),
      workspace('web'),
    ]);
    await flushPromises();
    expect(byTestId('stream-state').textContent).toContain('Live');
    expect(rows(wrapper)).toEqual(['row-alice/api', 'row-bob/web', 'row-alice/web']);
    expect(wrapper.text()).toContain('deprecated');

    const [ownerFilter, phaseFilter] = wrapper.findAllComponents({ name: 'VSelect' });
    ownerFilter!.vm.$emit('update:modelValue', 'bob');
    await flushPromises();
    expect(rows(wrapper)).toEqual(['row-bob/web']);
    // The retained volumes of the filtered user (FP8-F-05).
    expect(byTestId('volumes').textContent).toContain('old');

    ownerFilter!.vm.$emit('update:modelValue', null);
    phaseFilter!.vm.$emit('update:modelValue', 'Running');
    await flushPromises();
    expect(rows(wrapper)).toEqual(['row-alice/api', 'row-alice/web']);

    stream.emit('delete', { owner: 'alice', name: 'web' });
    await flushPromises();
    expect(rows(wrapper)).toEqual(['row-alice/api']);
    wrapper.unmount();
    expect(stream.closed).toBe(true);
  });

  it("stops another user's workspace through the admin route after asking", async () => {
    const fetch = mockRoutes({
      'GET /api/templates': [200, [template]],
      'PATCH /api/admin/users/bob/workspaces/web': [
        200,
        workspace('web', { owner: 'bob', running: false, phase: 'Stopping' }),
      ],
    });
    const wrapper = mountView();
    await flushPromises();
    stream.emit('snapshot', [workspace('web', { owner: 'bob' })]);
    await flushPromises();

    await wrapper.get('[data-testid="stop"]').trigger('click');
    await flushPromises();
    expect(byTestId('confirm').closest('.v-card')?.textContent).toContain('bob/web');
    byTestId('confirm').click();
    await flushPromises();

    const call = fetch.mock.calls.find(([u]) => u === '/api/admin/users/bob/workspaces/web');
    expect(call?.[1]?.method).toBe('PATCH');
    expect(JSON.parse(call?.[1]?.body as string)).toEqual({ running: false });
    expect(wrapper.find('[data-testid="start"]').exists()).toBe(true);
  });
});
