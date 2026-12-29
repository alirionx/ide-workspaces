import type { Workspace } from '../../api/workspaces';

export interface StartTarget {
  // The address to open once the workspace runs.
  url: string;
  // The port the browser asked for; its server does not run after a start (FP7-F-12).
  port?: string;
}

// startTarget returns where the start page leads (FP7-F-11, FP7-F-12): to the address the browser
// asked for, if it belongs to this workspace, otherwise to the workspace. rd comes from the address
// bar, so nothing else is ever accepted.
export function startTarget(
  rd: unknown,
  ws: Pick<Workspace, 'url' | 'portUrlTemplate'>,
): StartTarget {
  if (typeof rd !== 'string' || !URL.canParse(rd)) return { url: ws.url };
  const wanted = new URL(rd);
  if (wanted.username || wanted.password) return { url: ws.url };
  if (wanted.origin === new URL(ws.url).origin) return { url: wanted.href };
  const port = /^https:\/\/([0-9]{1,5})-/.exec(wanted.origin)?.[1];
  if (port && wanted.origin === ws.portUrlTemplate.replace('{port}', port)) {
    return { url: ws.url, port };
  }
  return { url: ws.url };
}
