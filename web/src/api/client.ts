// Thin wrapper around fetch for the web UI's REST API. Every error carries the HTTP status, the
// server's message, a stable code and the original Kubernetes error as details, so views can show
// an understandable message with the original expandable (NF-10).

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly code = '',
    readonly details = '',
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

// The CSRF token of the session goes into every write (NF-03); the auth store sets it.
let csrfToken = '';

export function setCsrfToken(token: string): void {
  csrfToken = token;
}

// Called when an API call answers 401 although the app believed to be signed in, e.g. after
// "sign out everywhere" in another browser; the app then shows the sign-in page.
let onUnauthorized: (() => void) | undefined;

export function setUnauthorizedHandler(handler: () => void): void {
  onUnauthorized = handler;
}

// reportUnauthorized tells the app that the session ended, e.g. from the event stream.
export function reportUnauthorized(): void {
  onUnauthorized?.();
}

type Method = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';

export interface RequestOptions {
  // Do not call the unauthorized handler on 401, e.g. for the sign-in itself.
  allowUnauthorized?: boolean;
}

export async function request<T>(
  method: Method,
  path: string,
  body?: unknown,
  options: RequestOptions = {},
): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  if (method !== 'GET' && csrfToken) headers['X-CSRF-Token'] = csrfToken;

  const res = await fetch(path, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: 'same-origin',
  });
  if (!res.ok) {
    let message = res.statusText || `HTTP ${res.status}`;
    let code = '';
    let details = '';
    try {
      const err = (await res.json()) as { error?: string; code?: string; details?: string };
      message = err.error ?? message;
      code = err.code ?? '';
      details = err.details ?? '';
    } catch {
      // Not a JSON error body; keep the status text.
    }
    if (res.status === 401 && !options.allowUnauthorized) onUnauthorized?.();
    throw new ApiError(res.status, message, code, details);
  }
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

export function getJSON<T>(path: string, options?: RequestOptions): Promise<T> {
  return request<T>('GET', path, undefined, options);
}

export interface HealthResponse {
  status: string;
  version: string;
}

export function fetchHealth(): Promise<HealthResponse> {
  return getJSON<HealthResponse>('/api/health');
}

// errorMessage returns a message for any thrown value.
export function errorMessage(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
