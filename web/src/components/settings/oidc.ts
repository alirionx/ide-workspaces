// Helpers for the OIDC settings of the Settings page (FP-17, ADR-0028).
import type { OidcSetting, OidcValues } from '../../api/settings';

export const defaultName = 'Single sign-on';
export const defaultGroupsClaim = 'groups';

export interface OidcForm extends OidcValues {
  // Write-only: empty keeps the stored one (FP17-F-06).
  clientSecret: string;
}

export const toForm = (v: OidcValues): OidcForm => ({
  ...v,
  scopes: [...v.scopes],
  allowedDomains: [...v.allowedDomains],
  allowedGroups: [...v.allowedGroups],
  clientSecret: '',
});

const list = (l: string[]) => l.map((x) => String(x).trim()).filter((x) => x !== '');

export const fromForm = (f: OidcForm): OidcValues => ({
  enabled: f.enabled,
  issuer: f.issuer.trim(),
  clientId: f.clientId.trim(),
  displayName: f.displayName.trim() || defaultName,
  scopes: list(f.scopes),
  groupsClaim: f.groupsClaim.trim() || defaultGroupsClaim,
  allowedDomains: list(f.allowedDomains).map((d) => d.toLowerCase()),
  allowedGroups: list(f.allowedGroups),
  caCertificate: f.caCertificate.trim(),
});

export function issuerRule(v: string): true | string {
  const text = v.trim();
  return (
    text === '' ||
    /^https:\/\/[^\s/?#@]+(\/[^\s?#]*)?$/.test(text) ||
    'An https:// URL, e.g. https://login.example.org/realms/main'
  );
}

export function domainsRule(domains: string[]): true | string {
  const label = '[a-z0-9]([a-z0-9-]*[a-z0-9])?';
  const domain = new RegExp(`^${label}(\\.${label})*$`, 'i');
  const bad = list(domains).find((d) => !domain.test(d));
  return bad === undefined || `"${bad}" is not an email domain, e.g. example.org`;
}

// secretKept reports whether the client secret may stay empty: a stored one is only reused for the
// issuer it was entered for (FP17-F-06).
export function secretKept(s: OidcSetting, issuer: string): boolean {
  const text = issuer.trim();
  return (
    text !== '' &&
    ((s.clientSecretSet && text === s.value.issuer) || (s.helm.enabled && text === s.helm.issuer))
  );
}

export interface Difference {
  label: string;
  before: string;
  after: string;
}

const texts: [string, (v: OidcValues) => string][] = [
  ['Sign-in', (v) => (v.enabled ? 'on' : 'off')],
  ['Issuer', (v) => v.issuer || 'none'],
  ['Client ID', (v) => v.clientId || 'none'],
  ['Name', (v) => v.displayName],
  ['Scopes', (v) => v.scopes.join(', ') || 'default'],
  ['Groups claim', (v) => v.groupsClaim],
  ['Allowed email domains', (v) => v.allowedDomains.join(', ') || 'not restricted'],
  ['Allowed groups', (v) => v.allowedGroups.join(', ') || 'not restricted'],
];

// differences lists the changed fields for the preview (FP17-F-15); secret tells what happens to the
// client secret, empty when it stays.
export function differences(before: OidcValues, after: OidcValues, secret: string): Difference[] {
  const rows = texts
    .map(([label, text]) => ({ label, before: text(before), after: text(after) }))
    .filter((r) => r.before !== r.after);
  const [oldCA, newCA] = [before.caCertificate.trim(), after.caCertificate.trim()];
  if (oldCA !== newCA) {
    rows.push({
      label: 'CA certificate',
      before: oldCA ? 'set' : 'none',
      after: newCA ? (oldCA ? 'replaced' : 'set') : 'none',
    });
  }
  if (secret) rows.push({ label: 'Client secret', before: 'not shown', after: secret });
  return rows;
}

// signedOut names the users who can sign in now and no longer after the change (FP17-F-15).
export function signedOut(s: OidcSetting, after: OidcValues): string[] {
  if (!s.value.enabled) return [];
  return s.users
    .filter((u) => u.issuer === s.value.issuer && !(after.enabled && after.issuer === u.issuer))
    .map((u) => u.username);
}

export const unrestricted = (v: OidcValues) =>
  v.enabled && v.allowedDomains.length === 0 && v.allowedGroups.length === 0;
