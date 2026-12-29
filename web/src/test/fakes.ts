import { vi } from 'vitest';
import type { Workspace } from '../api/workspaces';
import type { EventStream } from '../stores/workspaces';

// A fake EventSource: jsdom has none.
export class FakeStream implements EventStream {
  readyState = 1;
  onerror: ((ev: Event) => unknown) | null = null;
  closed = false;
  private readonly listeners = new Map<string, ((ev: MessageEvent<string>) => void)[]>();

  addEventListener(type: string, listener: (ev: MessageEvent<string>) => void): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }

  close(): void {
    this.readyState = 2;
    this.closed = true;
  }

  emit(type: string, data: unknown): void {
    for (const l of this.listeners.get(type) ?? []) {
      l(new MessageEvent(type, { data: JSON.stringify(data) }));
    }
  }

  fail(closed: boolean): void {
    if (closed) this.readyState = 2;
    this.onerror?.(new Event('error'));
  }
}

export type Route = [status: number, body?: unknown];

// mockRoutes answers fetch by "METHOD path" and records the calls.
export function mockRoutes(routes: Record<string, Route>) {
  const fn = vi.fn(async (url: string, init?: RequestInit) => {
    const [status, body] = routes[`${init?.method ?? 'GET'} ${url}`] ?? [
      404,
      { error: `no route for ${init?.method ?? 'GET'} ${url}` },
    ];
    return new Response(body === undefined ? null : JSON.stringify(body), { status });
  });
  vi.stubGlobal('fetch', fn);
  return fn;
}

export function workspace(name: string, over: Partial<Workspace> = {}): Workspace {
  return {
    owner: 'alice',
    name,
    template: 'base',
    image: 'ghcr.io/org/devbox:2',
    running: true,
    resources: { cpu: '1', memory: '2Gi', storage: '10Gi' },
    phase: 'Running',
    host: `alice-${name}.ide.test`,
    url: `https://alice-${name}.ide.test`,
    portUrlTemplate: `https://{port}-alice-${name}.ide.test`,
    updateAvailable: false,
    templateDeprecated: false,
    deleting: false,
    conditions: [],
    createdAt: '2026-12-07T09:00:00Z',
    idleTimeoutMinutes: 0,
    ...over,
  };
}
