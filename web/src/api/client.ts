// Thin wrapper around fetch for the web UI's REST API. Every error carries the HTTP status and the
// server's message, so views can translate it into a hint (NF-10).

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
    this.name = 'ApiError';
  }
}

export async function getJSON<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { Accept: 'application/json', ...init?.headers },
    credentials: 'same-origin',
  });
  if (!res.ok) {
    let message = res.statusText || `HTTP ${res.status}`;
    try {
      const body = (await res.json()) as { error?: string };
      if (body.error) message = body.error;
    } catch {
      // Not a JSON error body; keep the status text.
    }
    throw new ApiError(res.status, message);
  }
  return (await res.json()) as T;
}

export interface HealthResponse {
  status: string;
  version: string;
}

export function fetchHealth(): Promise<HealthResponse> {
  return getJSON<HealthResponse>('/api/health');
}
