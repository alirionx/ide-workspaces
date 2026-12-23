// Git credentials per user (FP13-F-01 to FP13-F-03, ADR-0021): users manage their own, admins see
// the hosts of a user. The API never returns a token.
import { getJSON, request } from './client';

export interface GitCredential {
  host: string;
  username: string;
  updatedAt: string;
}

export interface GitCredentials {
  // False while the installation has no Git credential namespace.
  enabled: boolean;
  credentials: GitCredential[];
}

export interface PutGitCredentialRequest {
  username: string;
  token: string;
}

const own = (host: string) => `/api/me/git-credentials/${encodeURIComponent(host)}`;

export const gitCredentialsApi = {
  listOwn: () => getJSON<GitCredentials>('/api/me/git-credentials'),
  put: (host: string, req: PutGitCredentialRequest) =>
    request<GitCredentials>('PUT', own(host), req),
  remove: (host: string) => request<void>('DELETE', own(host)),
  listOf: (username: string) =>
    getJSON<GitCredentials>(`/api/admin/users/${encodeURIComponent(username)}/git-credentials`),
};

// The rules of FP13-F-01, as the server checks them.
const hostPattern =
  /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*(:[0-9]{1,5})?$/;

export function hostRule(v: string): true | string {
  const host = v.trim().toLowerCase();
  const port = host.includes(':') ? Number(host.split(':')[1]) : 1;
  if (host.length <= 253 && hostPattern.test(host) && port >= 1 && port <= 65535) return true;
  return 'A host name with an optional port, e.g. github.com or git.example.com:3000, without https:// or a path.';
}

export function usernameRule(v: string): true | string {
  const name = v.trim();
  return (name !== '' && name.length <= 100) || 'Required, at most 100 characters.';
}

export function tokenRule(v: string): true | string {
  return (v !== '' && v.length <= 1024 && !/\s/.test(v)) || 'Required, without spaces.';
}
