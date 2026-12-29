// Platform settings for admins (FP-9, ADR-0027).
import { getJSON, request } from './client';
import type { Limits } from './limits';

export interface Setting<T> {
  // What applies.
  value: T;
  helm: T;
  // Changed in the UI, so it wins over the Helm value.
  changed: boolean;
}

export interface ContainerDefaults {
  cpu: string;
  memory: string;
}

// Read-only; the client secret is never sent (FP9-F-25).
export interface OidcSettings {
  enabled: boolean;
  issuer?: string;
  clientId?: string;
  displayName?: string;
  allowedDomains?: string[];
  allowedGroups?: string[];
}

export interface Settings {
  // Goes back with a change, so two admins do not overwrite each other (FP9-F-24).
  version: string;
  userLimits: Setting<Limits>;
  egressBlockedCIDRs: Setting<string[]>;
  containerDefaults: Setting<ContainerDefaults>;
  oidc: OidcSettings;
}

// Settings left out stay unchanged; null resets one to its Helm value.
export interface SettingsChange {
  userLimits?: Limits | null;
  egressBlockedCIDRs?: string[] | null;
  containerDefaults?: ContainerDefaults | null;
}

export const settingsApi = {
  get: () => getJSON<Settings>('/api/admin/settings'),
  update: (version: string, change: SettingsChange) =>
    request<Settings>('PATCH', '/api/admin/settings', { version, ...change }),
};
