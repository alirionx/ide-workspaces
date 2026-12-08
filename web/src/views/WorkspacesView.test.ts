import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import { setEventStreamFactory } from '../stores/workspaces';
import { FakeStream, mockRoutes, workspace } from '../test/fakes';
import WorkspacesView from './WorkspacesView.vue';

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

describe('WorkspacesView (FP5-F-02, FP5-F-04)', () => {
  let stream: FakeStream;

  beforeEach(() => {
    setEventStreamFactory(() => (stream = new FakeStream()));
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.innerHTML = '';
  });

  function mountView() {
    return mount(WorkspacesView, {
      attachTo: document.body,
      global: { plugins: [createPinia(), createVuetify()] },
    });
  }

  it('shows the workspaces live and the retained volumes', async () => {
    mockRoutes({
      'GET /api/templates': [200, [template]],
      'GET /api/volumes': [200, [{ name: 'old', size: '5Gi', retainedAt: '2026-12-01T10:00:00Z' }]],
    });
    const wrapper = mountView();
    await flushPromises();
    expect(byTestId('stream-state').textContent).toContain('Connecting');

    stream.emit('snapshot', [
      workspace('backend', { updateAvailable: true }),
      workspace('docs', {
        phase: 'Starting',
        conditions: [{ type: 'PodReady', status: 'False', message: 'Back-off pulling image' }],
      }),
    ]);
    await flushPromises();
    expect(byTestId('stream-state').textContent).toContain('Live');

    const backend = wrapper.get('[data-testid="workspace-backend"]');
    expect(backend.text()).toContain('Running');
    expect(backend.text()).toContain('Base');
    expect(backend.text()).toContain('devbox:2');
    expect(backend.find('[data-testid="update-badge"]').exists()).toBe(true);
    expect(backend.get('[data-testid="open"]').attributes('href')).toBe(
      'https://alice-backend.ide.test',
    );

    const docs = wrapper.get('[data-testid="workspace-docs"]');
    expect(docs.get('[data-testid="problem"]').text()).toContain('Back-off pulling image');
    expect(docs.get('[data-testid="open"]').classes()).toContain('v-btn--disabled');

    expect(wrapper.get('[data-testid="volumes"]').text()).toContain('old');

    stream.emit('upsert', workspace('backend', { phase: 'Stopped', running: false }));
    await flushPromises();
    expect(wrapper.get('[data-testid="workspace-backend"]').text()).toContain('Stopped');
    wrapper.unmount();
    expect(stream.closed).toBe(true);
  });

  it('asks before stopping and then stops', async () => {
    const fetch = mockRoutes({
      'GET /api/templates': [200, [template]],
      'GET /api/volumes': [200, []],
      'PATCH /api/workspaces/backend': [200, workspace('backend', { running: false })],
    });
    const wrapper = mountView();
    await flushPromises();
    stream.emit('snapshot', [workspace('backend')]);
    await flushPromises();

    await wrapper.get('[data-testid="stop"]').trigger('click');
    await flushPromises();
    expect(fetch).not.toHaveBeenCalledWith('/api/workspaces/backend', expect.anything());

    byTestId('confirm').click();
    await flushPromises();
    const call = fetch.mock.calls.find(([url]) => url === '/api/workspaces/backend');
    expect(call?.[1]?.method).toBe('PATCH');
    expect(JSON.parse(call?.[1]?.body as string)).toEqual({ running: false });
    expect(
      wrapper.get('[data-testid="workspace-backend"]').find('[data-testid="start"]').exists(),
    ).toBe(true);
  });

  it('shows an empty state', async () => {
    mockRoutes({ 'GET /api/templates': [200, []], 'GET /api/volumes': [200, []] });
    const wrapper = mountView();
    await flushPromises();
    stream.emit('snapshot', []);
    await flushPromises();
    expect(wrapper.find('[data-testid="empty"]').exists()).toBe(true);
  });
});
