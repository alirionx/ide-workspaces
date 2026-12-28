// How backups are shown, and the rules of the target form (FP-14).
import type { Backup, BackupTarget } from '../../api/backups';
import type { BackupSchedule, Workspace } from '../../api/workspaces';

const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];

export function formatSize(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${unit === 0 || value >= 100 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`;
}

export function formatTime(value?: string): string {
  return value ? new Date(value).toLocaleString() : '–';
}

export const backupTime = (b: Backup): string => b.startedAt ?? b.createdAt;

export function backupPhase(b: Backup): { label: string; color: string } {
  if (b.deleting) return { label: 'Deleting', color: 'grey' };
  if (b.phase === 'Completed')
    return b.message
      ? { label: 'Completed with a warning', color: 'warning' }
      : { label: 'Completed', color: 'success' };
  if (b.phase === 'Failed') return { label: 'Failed', color: 'error' };
  return { label: b.phase === 'Pending' ? 'Waiting' : 'Running', color: 'info' };
}

export function targetPhase(t: BackupTarget): { label: string; color: string } {
  if (t.phase === 'Ready') return { label: 'Ready', color: 'success' };
  if (t.phase === 'Failed') return { label: 'Failed', color: 'error' };
  return { label: 'Checking…', color: 'info' };
}

// busy reports whether the operator still works on a backup or the target, so the page refreshes.
export function busy(target: BackupTarget | null | undefined, backups: Backup[] = []): boolean {
  return (
    target?.phase === 'Checking' ||
    backups.some((b) => b.deleting || b.phase === 'Pending' || b.phase === 'Running')
  );
}

export const weekdays = [
  'Sunday',
  'Monday',
  'Tuesday',
  'Wednesday',
  'Thursday',
  'Friday',
  'Saturday',
];

const hourLabel = (hour: number) => `${String(hour).padStart(2, '0')}:00`;

export function scheduleLabel(s?: BackupSchedule): string {
  if (!s || s.frequency === 'off') return 'off';
  const at = `after ${hourLabel(s.hour)} UTC`;
  return s.frequency === 'daily' ? `daily ${at}` : `every ${weekdays[s.weekday]} ${at}`;
}

// hourItems are the hours of a schedule in UTC with the browser's local time today.
export function hourItems(now = new Date()): { title: string; value: number }[] {
  return Array.from({ length: 24 }, (_, hour) => {
    const at = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate(), hour));
    const local = at.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    return { title: `${hourLabel(hour)} UTC (${local} your time)`, value: hour };
  });
}

// backupInfo is the line about backups on a workspace card, '' without any (FP14-F-11).
export function backupInfo(ws: Workspace): string {
  const { backup, backupSchedule } = ws;
  if (!backup && !backupSchedule) return '';
  const last = backup?.active
    ? 'running or waiting'
    : backup?.lastSuccessAt
      ? `last ${formatTime(backup.lastSuccessAt)}`
      : 'none yet';
  return `Backup: ${last}${backupSchedule ? ` · ${scheduleLabel(backupSchedule)}` : ''}`;
}

const binary: Record<string, number> = { Ki: 1, Mi: 2, Gi: 3, Ti: 4, Pi: 5 };
const decimal: Record<string, number> = { k: 1, M: 2, G: 3, T: 4, P: 5 };

// quantityBytes parses a storage quantity such as 20Gi; NaN when it is none.
export function quantityBytes(q: string): number {
  const m = /^(\d+(?:\.\d+)?)(Ki|Mi|Gi|Ti|Pi|k|M|G|T|P)?$/.exec(q.trim());
  if (!m) return NaN;
  const suffix = m[2] ?? '';
  return Number(m[1]) * 1024 ** (binary[suffix] ?? 0) * 1000 ** (decimal[suffix] ?? 0);
}

// restoreStorage is the home size suggested for a restore: the template's default, or the backup's
// size with a quarter of free space when that is more (FP14-F-10).
export function restoreStorage(size: number, templateDefault: string): string {
  const wanted = Math.ceil((size * 1.25) / 1024 ** 3);
  return quantityBytes(templateDefault) >= wanted * 1024 ** 3 ? templateDefault : `${wanted}Gi`;
}

// The rules of FP14-F-01, as the server checks them.
export function endpointRule(v: string): true | string {
  return (
    /^https:\/\/[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:\d{1,5})?\/?$/i.test(v.trim()) ||
    'An https:// URL without a path, e.g. https://s3.example.com.'
  );
}

export function bucketRule(v: string): true | string {
  return (
    /^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$/.test(v.trim()) ||
    '3–63 lowercase letters, digits, dots or dashes.'
  );
}

export function regionRule(v: string): true | string {
  return /^[\w-]{0,64}$/.test(v.trim()) || 'Letters, digits, dashes and underscores only.';
}

export function prefixRule(v: string): true | string {
  const prefix = v.trim();
  return (
    prefix === '' ||
    (prefix.length <= 200 && /^[\w-][\w.-]*(\/[\w-][\w.-]*)*\/?$/.test(prefix)) ||
    'Names of letters, digits, dots, dashes and underscores, separated by /.'
  );
}

// caRule only catches obvious mistakes; the server parses the certificates.
export function caRule(v: string): true | string {
  const text = v.trim();
  if (text === '') return true;
  if (/-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(text))
    return 'This is a private key. Enter only the certificate of the CA.';
  return (
    /-----BEGIN CERTIFICATE-----[\s\S]+-----END CERTIFICATE-----/.test(text) ||
    'A certificate in PEM format, from -----BEGIN CERTIFICATE----- to -----END CERTIFICATE-----.'
  );
}

export function keyRule(v: string): true | string {
  return (v !== '' && v.length <= 256 && !/\s/.test(v)) || 'Required, without spaces.';
}
