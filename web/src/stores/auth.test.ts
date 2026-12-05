import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Me } from '../api/auth';
import { setCsrfToken } from '../api/client';
import { useAuthStore } from './auth';

const alice: Me = {
  username: 'alice',
  role: 'user',
  authType: 'local',
  mustChangePassword: false,
  csrfToken: 'csrf-alice',
};

type Route = [status: number, body?: unknown];

// routes answers fetch by "METHOD path".
function mockRoutes(routes: Record<string, Route>) {
  const fn = vi.fn(async (url: string, init?: RequestInit) => {
    const [status, body] = routes[`${init?.method ?? 'GET'} ${url}`] ?? [
      404,
      { error: 'no route' },
    ];
    return new Response(body === undefined ? null : JSON.stringify(body), { status });
  });
  vi.stubGlobal('fetch', fn);
  return fn;
}

describe('auth store (FP4-F-13)', () => {
  beforeEach(() => setActivePinia(createPinia()));
  afterEach(() => {
    vi.unstubAllGlobals();
    setCsrfToken('');
  });

  it('knows nobody without a session', async () => {
    mockRoutes({ 'GET /api/me': [401, { error: 'not signed in' }] });
    const auth = useAuthStore();
    expect(await auth.load()).toBeNull();
    expect(auth.loaded).toBe(true);
  });

  it('loads the user once', async () => {
    const fn = mockRoutes({ 'GET /api/me': [200, alice] });
    const auth = useAuthStore();
    await auth.load();
    await auth.load();
    expect(auth.me?.username).toBe('alice');
    expect(fn).toHaveBeenCalledOnce();
  });

  it('passes other errors on', async () => {
    mockRoutes({ 'GET /api/me': [500, { error: 'broken' }] });
    await expect(useAuthStore().load()).rejects.toThrow('broken');
  });

  it('signs in and uses the CSRF token for writes, then signs out', async () => {
    const fn = mockRoutes({
      'POST /api/auth/login': [200, alice],
      'POST /api/auth/logout-everywhere': [204],
    });
    const auth = useAuthStore();
    await auth.login('alice', 'correct horse battery');
    expect(auth.me?.username).toBe('alice');
    expect(auth.isAdmin).toBe(false);

    await auth.logoutEverywhere();
    const init = fn.mock.calls[1]![1]!;
    expect((init.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-alice');
    expect(auth.me).toBeNull();
  });

  it('forgets the user even when sign-out fails', async () => {
    mockRoutes({ 'POST /api/auth/login': [200, alice], 'POST /api/auth/logout': [500, {}] });
    const auth = useAuthStore();
    await auth.login('alice', 'x');
    await expect(auth.logout()).rejects.toThrow();
    expect(auth.me).toBeNull();
  });
});
