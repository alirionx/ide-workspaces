import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createMemoryHistory, createRouter } from 'vue-router';
import { createVuetify } from 'vuetify';
import type { Role } from '../api/auth';
import { startTarget } from '../components/workspaces/start';
import { useAuthStore } from '../stores/auth';
import { setEventStreamFactory } from '../stores/workspaces';
import { FakeStream, mockRoutes, workspace } from '../test/fakes';
import StartView from './StartView.vue';

const box = workspace('box', { running: false, phase: 'Stopped' });

describe('startTarget (FP7-F-11, FP7-F-12)', () => {
  it.each([
    ['https://alice-box.ide.test/?folder=/x', { url: 'https://alice-box.ide.test/?folder=/x' }],
    ['https://5173-alice-box.ide.test/docs', { url: box.url, port: '5173' }],
    [undefined, { url: box.url }],
    ['', { url: box.url }],
    ['/x', { url: box.url }],
    ['https://evil.test/', { url: box.url }],
    ['https://alice-box.ide.test.evil.test/', { url: box.url }],
    ['https://alice-box.ide.test@evil.test/', { url: box.url }],
    ['https://user@alice-box.ide.test/', { url: box.url }],
    ['http://alice-box.ide.test/', { url: box.url }],
    ['https://alice-other.ide.test/', { url: box.url }],
    ['https://5173-alice-other.ide.test/', { url: box.url }],
    ['javascript:alert(1)', { url: box.url }],
  ])('leads from %j to %j', (rd, want) => {
    expect(startTarget(rd, box)).toEqual(want);
  });
});

describe('StartView (FP7-F-11)', () => {
  let stream: FakeStream;
  let streamUrl = '';
  const assign = vi.fn();

  beforeEach(() => {
    streamUrl = '';
    assign.mockClear();
    setEventStreamFactory((url) => {
      streamUrl = url;
      return (stream = new FakeStream());
    });
    vi.stubGlobal('location', { assign, origin: 'https://app.ide.test' });
  });
  afterEach(() => vi.unstubAllGlobals());

  async function show(rd: string, username = 'alice', role: Role = 'user') {
    const pinia = createPinia();
    setActivePinia(pinia);
    useAuthStore().setMe({
      username,
      role,
      authType: 'local',
      mustChangePassword: false,
      csrfToken: 'csrf',
    });
    const empty = { template: '<div />' };
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/', name: 'home', component: empty },
        { path: '/admin/workspaces', name: 'all-workspaces', component: empty },
        { path: '/start/:owner/:name', name: 'start', component: empty },
      ],
    });
    await router.push({ path: '/start/alice/box', query: { rd } });
    const wrapper = mount(StartView, {
      props: { owner: 'alice', name: 'box' },
      global: { plugins: [pinia, router, createVuetify()] },
    });
    await flushPromises();
    return wrapper;
  }

  it('starts on a click only, follows the start and opens the requested address', async () => {
    const rd = 'https://alice-box.ide.test/?folder=/home/coder/x';
    const fetch = mockRoutes({
      'PATCH /api/workspaces/box': [200, { ...box, running: true }],
    });
    const wrapper = await show(rd);
    expect(streamUrl).toBe('/api/events');
    stream.emit('snapshot', [
      {
        ...box,
        idle: {
          timeoutMinutes: 60,
          stoppedAt: '2026-12-29T10:00:00Z',
          stoppedAfterMinutes: 60,
        },
      },
    ]);
    await flushPromises();
    expect(wrapper.get('[data-testid="start-state"]').text()).toContain('after 1 hour without use');
    expect(fetch).not.toHaveBeenCalled();

    await wrapper.get('[data-testid="start"]').trigger('click');
    await flushPromises();
    expect(JSON.parse(fetch.mock.calls[0]?.[1]?.body as string)).toEqual({ running: true });
    expect(wrapper.get('[data-testid="start-state"]').text()).toContain('Starting');
    stream.emit('upsert', { ...box, running: true, phase: 'Starting' });
    await flushPromises();
    expect(assign).not.toHaveBeenCalled();
    stream.emit('upsert', { ...box, running: true, phase: 'Running' });
    await flushPromises();
    expect(assign).toHaveBeenCalledExactlyOnceWith(rd);
  });

  it('opens the editor instead of a port and says why', async () => {
    const wrapper = await show('https://5173-alice-box.ide.test/');
    stream.emit('snapshot', [{ ...box, running: true, phase: 'Starting' }]);
    await flushPromises();
    expect(wrapper.get('[data-testid="start-port"]').text()).toContain('port 5173');
    stream.emit('upsert', { ...box, running: true, phase: 'Running' });
    await flushPromises();
    expect(assign).toHaveBeenCalledExactlyOnceWith(box.url);
  });

  it('shows why a start failed', async () => {
    const wrapper = await show('');
    stream.emit('snapshot', [
      {
        ...box,
        running: true,
        phase: 'Failed',
        conditions: [{ type: 'PodReady', status: 'False', message: 'no node' }],
      },
    ]);
    await flushPromises();
    expect(wrapper.get('[data-testid="start-failed"]').text()).toContain('no node');
    expect(assign).not.toHaveBeenCalled();
  });

  it('offers to open a workspace that already runs, without a redirect', async () => {
    const wrapper = await show('https://alice-box.ide.test/x');
    stream.emit('snapshot', [{ ...box, running: true, phase: 'Running' }]);
    await flushPromises();
    expect(assign).not.toHaveBeenCalled();
    await wrapper.get('[data-testid="open"]').trigger('click');
    expect(assign).toHaveBeenCalledExactlyOnceWith('https://alice-box.ide.test/x');
  });

  it('starts the workspace of another user through the admin routes', async () => {
    const fetch = mockRoutes({
      'PATCH /api/admin/users/alice/workspaces/box': [200, { ...box, running: true }],
    });
    const wrapper = await show('', 'root', 'admin');
    expect(streamUrl).toBe('/api/admin/events');
    stream.emit('snapshot', [box]);
    await flushPromises();
    await wrapper.get('[data-testid="start"]').trigger('click');
    await flushPromises();
    expect(fetch).toHaveBeenCalledOnce();
  });

  it('knows no workspace of another user without the admin role, nor a missing one', async () => {
    const other = await show('', 'bob');
    expect(streamUrl).toBe('');
    expect(other.text()).toContain('no such workspace');
    const wrapper = await show('');
    stream.emit('snapshot', []);
    await flushPromises();
    expect(wrapper.text()).toContain('no such workspace');
  });
});
