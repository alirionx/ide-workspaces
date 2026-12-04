import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useHealthStore } from './health';

function mockFetch(status: number, body: unknown): void {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response(JSON.stringify(body), { status, statusText: 'Status' })),
  );
}

describe('health store (FP0-F-03)', () => {
  beforeEach(() => setActivePinia(createPinia()));
  afterEach(() => vi.unstubAllGlobals());

  it('reports ok and the version', async () => {
    mockFetch(200, { status: 'ok', version: 'v0.1.0' });
    const health = useHealthStore();
    await health.check();
    expect(health.state).toBe('ok');
    expect(health.version).toBe('v0.1.0');
    expect(health.error).toBe('');
  });

  it('reports the server error message', async () => {
    mockFetch(503, { error: 'not ready' });
    const health = useHealthStore();
    await health.check();
    expect(health.state).toBe('error');
    expect(health.error).toBe('not ready');
  });

  it('reports a network failure', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => {
        throw new TypeError('Failed to fetch');
      }),
    );
    const health = useHealthStore();
    await health.check();
    expect(health.state).toBe('error');
    expect(health.error).toBe('Failed to fetch');
  });
});
