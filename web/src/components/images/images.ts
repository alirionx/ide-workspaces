// Rules and helpers of the image pages, kept free of Vue so they are easy to test (FP11-F-04,
// FP11-F-05).
import type { Build, BuildState, Feature } from '../../api/images';

// The rules of the backend (imagedef): an image name is a registry path component.
const imageNamePattern = /^[a-z0-9]+([._-][a-z0-9]+)*$/;
const versionPattern = /^(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})\.(0|[1-9]\d{0,8})$/;
const repoNamePattern = /^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$/;

export function imageNameRule(v: string): true | string {
  return (
    (v.length <= 63 && imageNamePattern.test(v)) ||
    '1–63 lowercase letters or digits, separated by single dots, dashes or underscores.'
  );
}

export function repoNameRule(v: string): true | string {
  return (
    repoNamePattern.test(v) ||
    '1–40 lowercase letters, digits or dashes, starting with a letter and ending with a letter or digit.'
  );
}

export function versionRule(v: string): true | string {
  return versionPattern.test(v) || 'A version X.Y.Z, e.g. 1.0.0.';
}

// compareVersions compares two X.Y.Z versions; anything else sorts first.
export function compareVersions(a: string, b: string): number {
  const parse = (v: string) => (versionPattern.test(v) ? v.split('.').map(Number) : [-1, -1, -1]);
  const [x, y] = [parse(a), parse(b)];
  for (let i = 0; i < 3; i++) {
    if (x[i] !== y[i]) return (x[i] ?? 0) - (y[i] ?? 0);
  }
  return 0;
}

// nextVersion proposes the version of a change: the next patch version.
export function nextVersion(v: string): string {
  if (!versionPattern.test(v)) return '1.0.0';
  const [major, minor, patch] = v.split('.').map(Number);
  return `${major}.${minor}.${(patch ?? 0) + 1}`;
}

// A Feature as the form edits it: the options as JSON text.
export interface FeatureRow {
  id: string;
  options: string;
}

export function toRows(features: Feature[]): FeatureRow[] {
  return features.map((f) => ({
    id: f.id,
    options: Object.keys(f.options ?? {}).length ? JSON.stringify(f.options) : '',
  }));
}

// optionsError checks the options of a Feature: empty, or a JSON object.
export function optionsError(text: string): string {
  if (text.trim() === '') return '';
  try {
    const v: unknown = JSON.parse(text);
    if (v !== null && typeof v === 'object' && !Array.isArray(v)) return '';
  } catch {
    // reported below
  }
  return 'Options must be a JSON object, e.g. {"version": "22"}.';
}

// fromRows turns the form's rows into Features; rows without an ID are dropped.
export function fromRows(rows: FeatureRow[]): Feature[] {
  return rows
    .filter((r) => r.id.trim() !== '')
    .map((r) => ({
      id: r.id.trim(),
      options: r.options.trim() ? (JSON.parse(r.options) as Record<string, unknown>) : {},
    }));
}

export function buildRunning(state: BuildState | undefined): boolean {
  return state === 'queued' || state === 'running';
}

export function buildColor(state: BuildState): string {
  switch (state) {
    case 'succeeded':
      return 'success';
    case 'failed':
      return 'error';
    case 'queued':
    case 'running':
      return 'info';
    default:
      return '';
  }
}

export function buildLabel(b: Build): string {
  return b.state.charAt(0).toUpperCase() + b.state.slice(1);
}

export function shortSHA(sha: string): string {
  return sha.slice(0, 7);
}

// The page refreshes the builds of an image every pollInterval while one runs, and for
// pendingWindow after a save or rebuild, until the provider reports the new run (ADR-0019).
export const pollInterval = 10_000;
export const pendingWindow = 120_000;

// shouldPoll decides whether an image's builds need another refresh.
export function shouldPoll(
  running: boolean,
  pendingSince: number | undefined,
  now: number,
): boolean {
  return running || (pendingSince !== undefined && now - pendingSince < pendingWindow);
}
