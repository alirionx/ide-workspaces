import { execFileSync } from 'node:child_process';

// kubectl with the kubeconfig of the test (make test-e2e sets KUBECONFIG). The flow of FP-12 uses it
// for what a user would type into the workspace's terminal; it never changes cluster resources.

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
