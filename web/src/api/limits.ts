// Limits per user and what they have in use (FP-9, ADR-0026).
import { getJSON } from './client';

// A missing field is unlimited.
export interface Limits {
  workspaces?: number;
  cpu?: string;
  memory?: string;
  storage?: string;
}

export interface Used {
  // All workspaces, also stopped ones.
  workspaces: number;
  // Of the running workspaces, with their Docker sidecars.
  cpu: string;
  memory: string;
  // Of all home volumes, also retained ones.
  storage: string;
}

export interface LimitsInfo {
  limits: Limits;
  used: Used;
  // The part of the used storage in retained volumes.
  retainedStorage: string;
}

export const limitsApi = {
  // The limits of the signed-in user, or for admins those of an owner.
  get: (owner?: string) =>
    getJSON<LimitsInfo>(
      owner ? `/api/admin/users/${encodeURIComponent(owner)}/limits` : '/api/me/limits',
    ),
};
