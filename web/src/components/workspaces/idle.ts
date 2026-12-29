// The idle shutdown in the UI (FP-7, ADR-0025): times without use in minutes, 0 for never.
import type { IdleTimeout, Workspace } from '../../api/workspaces';

const presets = [30, 60, 120, 240, 480, 1440];

// The bounds of a time, as the server checks them.
export const minIdleMinutes = 5;
export const maxIdleMinutes = 7 * 24 * 60;

// idleTime names a time, e.g. "30 minutes", "1 hour" or "2 days".
export function idleTime(minutes: number): string {
  const [value, unit] =
    minutes % 1440 === 0
      ? [minutes / 1440, 'day']
      : minutes % 60 === 0
        ? [minutes / 60, 'hour']
        : [minutes, 'minute'];
  return `${value} ${unit}${value === 1 ? '' : 's'}`;
}

// idleChoice returns the time to start a form with: the workspace's own, or the maximum of the
// template where that is shorter or the workspace has none.
export function idleChoice(own: number, template?: IdleTimeout): number {
  const max = template?.maxMinutes ?? 0;
  return max > 0 && (own === 0 || own > max) ? max : own;
}

// idleOptions lists the times a user may choose (FP7-F-13): the presets, the template's default and
// maximum and the current value, up to the maximum; never only without a maximum.
export function idleOptions(
  current: number,
  template?: IdleTimeout,
): { title: string; value: number }[] {
  const max = template?.maxMinutes ?? 0;
  const values = [...presets, current, template?.defaultMinutes ?? 0, max].filter(
    (m) => m > 0 && (max === 0 || m <= max),
  );
  const times = [...new Set(values)]
    .sort((a, b) => a - b)
    .map((m) => ({ title: idleTime(m), value: m }));
  return max > 0 ? times : [{ title: 'Never', value: 0 }, ...times];
}

export function idleHint(template?: IdleTimeout): string {
  const text =
    'The workspace stops after this time without an open browser tab. Your home is kept, but programs, builds and containers that still run are ended.';
  const def = template
    ? `Default: ${idleTime(template.defaultMinutes)}, from the template.`
    : 'Default: never.';
  const max = template?.maxMinutes
    ? ` This template allows at most ${idleTime(template.maxMinutes)}.`
    : '';
  return `${text} ${def}${max}`;
}

// idleInfo is the line on the card and in the admins' table (FP7-F-14): that the operator stopped
// the workspace, or the time that applies.
export function idleInfo(ws: Workspace): string {
  const idle = ws.idle;
  if (!idle || ws.deleting) return '';
  if (!ws.running && idle.stoppedAt) {
    return `Stopped on ${new Date(idle.stoppedAt).toLocaleString()} after ${idleTime(idle.stoppedAfterMinutes ?? 0)} without use`;
  }
  return idle.timeoutMinutes > 0 ? `Stops after ${idleTime(idle.timeoutMinutes)} without use` : '';
}

// idleMinutesRule checks an optional number of minutes in the template dialog.
export function idleMinutesRule(text: string): true | string {
  const value = text.trim();
  if (value === '') return true;
  const minutes = /^[0-9]{1,5}$/.test(value) ? Number(value) : NaN;
  return minutes >= minIdleMinutes && minutes <= maxIdleMinutes
    ? true
    : `Enter ${minIdleMinutes} to ${maxIdleMinutes} minutes (7 days), or leave it empty.`;
}
