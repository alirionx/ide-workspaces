// User administration for admins (FP4-F-12).
import type { AuthType, Role } from './auth';
import { getJSON, request } from './client';
import type { Limits, Used } from './limits';

export interface User {
  username: string;
  displayName?: string;
  email?: string;
  role: Role;
  authType: AuthType;
  disabled: boolean;
  mustChangePassword: boolean;
  namespace?: string;
  namespaceReady: boolean;
  // Prefilled when an admin creates a workspace for the user (FP12-F-08).
  dotfilesRepo?: string;
  lastLogin?: string;
  createdAt: string;
  // The user's own limits, null while the default applies (FP9-F-15).
  limits: Limits | null;
  effectiveLimits: Limits;
  used: Used;
}

export interface CreateUserRequest {
  username: string;
  displayName: string;
  email: string;
  role: Role;
  password: string;
}

export interface UpdateUserRequest {
  displayName?: string;
  email?: string;
  role?: Role;
  disabled?: boolean;
  // Replaces the own limits as a whole; null returns to the default.
  limits?: Limits | null;
}

const path = (username: string) => `/api/users/${encodeURIComponent(username)}`;

export const usersApi = {
  list: () => getJSON<User[]>('/api/users'),
  get: (username: string) => getJSON<User>(path(username)),
  create: (req: CreateUserRequest) => request<User>('POST', '/api/users', req),
  update: (username: string, req: UpdateUserRequest) => request<User>('PATCH', path(username), req),
  resetPassword: (username: string, password: string) =>
    request<User>('POST', `${path(username)}/password`, { password }),
  remove: (username: string) => request<void>('DELETE', path(username)),
};
