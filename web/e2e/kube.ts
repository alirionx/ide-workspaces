import { execFileSync } from 'node:child_process';
import { test } from '@playwright/test';
import { users } from './users';

// kubectl with the kubeconfig of the test (make test-e2e sets KUBECONFIG). The flow of FP-12 uses it
// for what a user would type into the workspace's terminal, that of FP-17 for Dex and to clean up
// after itself, and every flow for diagnostics after a failure.

export function kubectl(...args: string[]): string {
  return execFileSync('kubectl', args, { encoding: 'utf8', timeout: 5 * 60_000 }).trim();
}

// userNamespace is the namespace of a user as the operator reports it.
export function userNamespace(username: string): string {
  return kubectl('get', 'workspaceuser', username, '-o', 'jsonpath={.status.namespace}');
}

export interface ExecResult {
  code: number;
  output: string;
}

// execInWorkspace runs a shell command in a container of a running workspace, by default in ide
// as its user.
export function execInWorkspace(
  namespace: string,
  workspace: string,
  script: string,
  container = 'ide',
): ExecResult {
  const pod = kubectl(
    '-n',
    namespace,
    'get',
    'pods',
    '-l',
    `ide.appscape.xyz/workspace=${workspace}`,
    '--field-selector=status.phase=Running',
    '-o',
    'jsonpath={.items[0].metadata.name}',
  );
  try {
    const output = execFileSync(
      'kubectl',
      ['-n', namespace, 'exec', pod, '-c', container, '--', 'sh', '-c', script],
      { encoding: 'utf8', timeout: 5 * 60_000, stdio: ['ignore', 'pipe', 'pipe'] },
    );
    return { code: 0, output };
  } catch (e) {
    const err = e as { status?: number; stdout?: string; stderr?: string };
    return { code: err.status ?? -1, output: `${err.stdout ?? ''}${err.stderr ?? ''}` };
  }
}

// dumpOnFailure registers an afterEach hook that prints what explains a failed start into the test's output, before the global
// teardown removes the test's namespaces: the node's allocated resources, the pods, and in the
// namespaces of the test's users the workspaces, the pods' details, events and container logs,
// also of restarted containers. Workspace pods hold no session credentials (ADR-0002) and only
// reference the Git credential Secret (ADR-0021), so their details and logs may go into a CI log.
export function dumpOnFailure(): void {
  // Playwright requires the fixtures as an object pattern, even when none are used.
  // eslint-disable-next-line no-empty-pattern
  test.afterEach(({}, testInfo) => {
    if (testInfo.status !== testInfo.expectedStatus) dump();
  });
}

function dump(): void {
  const show = (title: string, ...args: string[]) => {
    let out: string;
    try {
      out = execFileSync('kubectl', args, { encoding: 'utf8', timeout: 60_000 });
    } catch (e) {
      out = String((e as { stderr?: string }).stderr ?? e);
    }
    console.log(`----- ${title}\n${out}`);
  };
  const logs = ['logs', '-l', 'ide.appscape.xyz/workspace', '--all-containers', '--prefix'];
  show('nodes', 'describe', 'nodes');
  show('pods', 'get', 'pods', '-A', '-o', 'wide');
  for (const u of users()) {
    const ns = namespaceOf(u.username);
    if (!ns) continue;
    show(`${ns}: workspaces`, '-n', ns, 'get', 'workspaces', '-o', 'yaml');
    show(`${ns}: pods`, '-n', ns, 'describe', 'pods');
    show(`${ns}: events`, '-n', ns, 'get', 'events', '--sort-by=.lastTimestamp');
    show(`${ns}: logs`, '-n', ns, ...logs, '--tail=80');
    show(`${ns}: logs of restarted containers`, '-n', ns, ...logs, '--previous', '--tail=80');
  }
}

function namespaceOf(username: string): string {
  try {
    return userNamespace(username);
  } catch {
    return '';
  }
}
