import type { Workspace } from '../../api/workspaces';

// How a workspace's state is shown: label and Vuetify color.
export function phaseInfo(ws: Workspace): { label: string; color: string } {
  if (ws.deleting) return { label: 'Deleting', color: 'grey' };
  switch (ws.phase) {
    case 'Running':
      return { label: 'Running', color: 'success' };
    case 'Starting':
    case 'Pending':
    case 'Restoring':
      return { label: ws.phase, color: 'info' };
    case 'Failed':
      return { label: 'Failed', color: 'error' };
    default:
      return { label: ws.phase, color: 'grey' };
  }
}

// problem returns the message of the first condition that is not met, for a hint on the card.
export function problem(ws: Workspace): string {
  if (ws.deleting || ws.phase === 'Stopped') return '';
  const failed = ws.conditions.find((c) => c.status === 'False' && c.reason !== 'Stopped');
  return failed?.message ?? '';
}

// dockerLabel describes the Docker setting of a template or workspace (FP12-F-06).
export function dockerLabel(docker?: { cpu: string; memory: string }): string {
  return docker ? `Docker with ${docker.cpu} CPU · ${docker.memory}` : 'no Docker';
}

// sameDocker reports whether two Docker settings are equal (FP12-F-02).
export function sameDocker(
  a?: { cpu: string; memory: string },
  b?: { cpu: string; memory: string },
): boolean {
  return a?.cpu === b?.cpu && a?.memory === b?.memory;
}

// shortImage drops the registry and the digest, e.g. ghcr.io/org/devbox:1.2@sha256:… → devbox:1.2.
export function shortImage(image: string): string {
  const withoutDigest = image.split('@')[0] ?? image;
  return withoutDigest.split('/').pop() ?? withoutDigest;
}
