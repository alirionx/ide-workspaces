import type { Workspace } from '../../api/workspaces';

// Port hosts of a workspace (FP10-F-01, FP10-F-09), with the rules the server checks.
const codeServerPort = 8080;

// parsePort returns the port, or null for anything that has no port host.
export function parsePort(text: string): number | null {
  const value = text.trim();
  if (!/^[1-9][0-9]{0,4}$/.test(value)) return null;
  const port = Number(value);
  return port <= 65535 && port !== codeServerPort ? port : null;
}

export function portRule(text: string): true | string {
  if (parsePort(text) !== null) return true;
  return text.trim() === String(codeServerPort)
    ? 'Port 8080 is VS Code itself; use the Open button of the workspace.'
    : 'Enter a port from 1 to 65535.';
}

export function portUrl(workspace: Pick<Workspace, 'portUrlTemplate'>, port: number): string {
  return workspace.portUrlTemplate.replace('{port}', String(port));
}
