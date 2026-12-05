import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, request, setCsrfToken, setUnauthorizedHandler } from './client';

function mockFetch(status: number, body?: unknown) {
  const fn = vi.fn(
    async (_url: string, _init?: RequestInit) =>
      new Response(body === undefined ? null : JSON.stringify(body), { status }),
  );
  vi.stubGlobal('fetch', fn);
  return fn;
}

function headers(fn: ReturnType<typeof mockFetch>): Record<string, string> {
  return fn.mock.calls[0]![1]!.headers as Record<string, string>;
}

describe('API client (NF-03, NF-10)', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    setCsrfToken('');
    setUnauthorizedHandler(() => {});
  });

  it('sends the CSRF token with writes only', async () => {
    setCsrfToken('token-1');
    let fn = mockFetch(200, {});
    await request('POST', '/api/test', { a: 1 });
    expect(headers(fn)['X-CSRF-Token']).toBe('token-1');
    expect(headers(fn)['Content-Type']).toBe('application/json');

    fn = mockFetch(200, {});
    await request('GET', '/api/test');
    expect(headers(fn)['X-CSRF-Token']).toBeUndefined();
  });

  it('returns undefined for 204', async () => {
    mockFetch(204);
    await expect(request('DELETE', '/api/users/bob')).resolves.toBeUndefined();
  });

  it('carries message, code and details of an error', async () => {
    mockFetch(409, {
      error: 'creating the user failed: the name is taken',
      code: 'conflict',
      details: 'orig',
    });
    const err = await request('POST', '/api/users', {}).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({
      status: 409,
      message: 'creating the user failed: the name is taken',
      code: 'conflict',
      details: 'orig',
    });
  });

  it('reports a lost session unless the caller expects 401', async () => {
    const handler = vi.fn();
    setUnauthorizedHandler(handler);
    mockFetch(401, { error: 'not signed in', code: 'unauthenticated' });
    await expect(request('GET', '/api/users')).rejects.toThrow('not signed in');
    expect(handler).toHaveBeenCalledOnce();

    await expect(
      request('POST', '/api/auth/login', {}, { allowUnauthorized: true }),
    ).rejects.toThrow();
    expect(handler).toHaveBeenCalledOnce();
  });
});
