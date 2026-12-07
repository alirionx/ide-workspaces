import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setUnauthorizedHandler } from '../api/client';
import { FakeStream, mockRoutes, workspace } from '../test/fakes';
import { setEventStreamFactory, useWorkspacesStore } from './workspaces';

describe('workspaces store (FP5-F-10)', () => {
  let streams: FakeStream[];

  beforeEach(() => {
    setActivePinia(createPinia());
    streams = [];
    setEventStreamFactory(() => {
      const s = new FakeStream();
      streams.push(s);
      return s;
    });
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    setUnauthorizedHandler(() => {});
  });

  it('follows snapshot, upsert and delete', async () => {
    const fetch = mockRoutes({ 'GET /api/volumes': [200, [{ name: 'old', size: '1Gi' }]] });
    const store = useWorkspacesStore();
    store.connect();
    store.connect(); // one stream only
    expect(streams).toHaveLength(1);
    expect(store.state).toBe('connecting');

    const s = streams[0]!;
    s.emit('snapshot', [workspace('b'), workspace('d')]);
    expect(store.state).toBe('live');
    expect(store.items.map((w) => w.name)).toEqual(['b', 'd']);

    s.emit('upsert', workspace('c'));
    s.emit('upsert', workspace('b', { running: false }));
    expect(store.items.map((w) => [w.name, w.running])).toEqual([
      ['b', false],
      ['c', true],
      ['d', true],
    ]);

    s.emit('delete', { name: 'c' });
    expect(store.items.map((w) => w.name)).toEqual(['b', 'd']);
    await vi.waitFor(() => expect(store.volumes).toHaveLength(1));
    expect(fetch).toHaveBeenCalledWith('/api/volumes', expect.anything());
  });

  it('lets the browser retry a dropped stream', () => {
    const store = useWorkspacesStore();
    store.connect();
    streams[0]!.fail(false);
    expect(store.state).toBe('reconnecting');
    expect(streams).toHaveLength(1);
  });

  it('opens a new stream after the server refused one, if still signed in', async () => {
    mockRoutes({ 'GET /api/me': [200, { username: 'alice' }] });
    const store = useWorkspacesStore();
    store.connect();
    streams[0]!.fail(true);
    await vi.advanceTimersByTimeAsync(1000);
    expect(streams).toHaveLength(2);
  });

  it('signs out when the session ended', async () => {
    const unauthorized = vi.fn();
    setUnauthorizedHandler(unauthorized);
    mockRoutes({ 'GET /api/me': [401, { error: 'not signed in' }] });
    const store = useWorkspacesStore();

    store.connect();
    streams[0]!.emit('signout', {});
    expect(streams[0]!.closed).toBe(true);
    expect(unauthorized).toHaveBeenCalledOnce();

    store.connect();
    streams[1]!.fail(true);
    await vi.advanceTimersByTimeAsync(1000);
    expect(unauthorized).toHaveBeenCalledTimes(2);
    expect(streams).toHaveLength(2);
  });
});
