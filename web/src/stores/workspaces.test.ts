import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { setUnauthorizedHandler } from '../api/client';
import { FakeStream, mockRoutes, workspace } from '../test/fakes';
import { setEventStreamFactory, useAdminWorkspacesStore, useWorkspacesStore } from './workspaces';

describe('workspaces store (FP5-F-10)', () => {
  let streams: FakeStream[];
  let urls: string[];

  beforeEach(() => {
    setActivePinia(createPinia());
    streams = [];
    urls = [];
    setEventStreamFactory((url) => {
      const s = new FakeStream();
      streams.push(s);
      urls.push(url);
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

    s.emit('delete', { owner: 'alice', name: 'c' });
    expect(store.items.map((w) => w.name)).toEqual(['b', 'd']);
    await vi.waitFor(() => expect(store.volumes).toHaveLength(1));
    expect(fetch).toHaveBeenCalledWith('/api/volumes', expect.anything());
  });

  it('follows the workspaces of all users for admins (FP8-F-02)', () => {
    const fetch = mockRoutes({});
    const store = useAdminWorkspacesStore();
    store.connect();
    expect(urls).toEqual(['/api/admin/events']);

    const s = streams[0]!;
    s.emit('snapshot', [workspace('web', { owner: 'bob' }), workspace('web')]);
    s.emit('upsert', workspace('api', { owner: 'bob' }));
    s.emit('upsert', workspace('web', { owner: 'bob', running: false }));
    expect(store.items.map((w) => [w.owner, w.name, w.running])).toEqual([
      ['alice', 'web', true],
      ['bob', 'api', true],
      ['bob', 'web', false],
    ]);

    // A workspace of the same name of another user stays.
    s.emit('delete', { owner: 'bob', name: 'web' });
    expect(store.items.map((w) => `${w.owner}/${w.name}`)).toEqual(['alice/web', 'bob/api']);
    // The admin's own retained volumes are not this page's business.
    expect(fetch).not.toHaveBeenCalled();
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
