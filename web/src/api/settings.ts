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

// The OIDC settings without the client secret, which is never sent (FP17-F-06).
export interface OidcValues {
  enabled: boolean;
  issuer: string;
  clientId: string;
  displayName: string;
  scopes: string[];
  groupsClaim: string;
  allowedDomains: string[];
  allowedGroups: string[];
  caCertificate: string;
}

export interface OidcSetting extends Setting<OidcValues> {
  clientSecretSet: boolean;
  redirectUri: string;
  // Enabled users of any provider, for the preview of a change (FP17-F-15).
  users: { username: string; issuer: string }[];
  // An enabled admin can sign in with a password (FP17-F-16).
  localAdmin: boolean;
}

// An empty secret keeps the stored one for the same issuer.
export interface OidcChange extends OidcValues {
  clientSecret: string;
}

export interface OidcTest {
  ok: boolean;
  message?: string;
  issuer?: string;
  scopes?: string[];
  claims?: string[];
  pkce?: string[];
}

export interface Settings {
  // Goes back with a change, so two admins do not overwrite each other (FP9-F-24).
  version: string;
  userLimits: Setting<Limits>;
  egressBlockedCIDRs: Setting<string[]>;
  containerDefaults: Setting<ContainerDefaults>;
  oidc: OidcSetting;
}

// Settings left out stay unchanged; null resets one to its Helm value.
export interface SettingsChange {
  userLimits?: Limits | null;
  egressBlockedCIDRs?: string[] | null;
  containerDefaults?: ContainerDefaults | null;
  oidc?: OidcChange | null;
}

export const settingsApi = {
  get: () => getJSON<Settings>('/api/admin/settings'),
  update: (version: string, change: SettingsChange) =>
    request<Settings>('PATCH', '/api/admin/settings', { version, ...change }),
  testOidc: (issuer: string, caCertificate: string) =>
    request<OidcTest>('POST', '/api/admin/settings/oidc/test', { issuer, caCertificate }),
};
