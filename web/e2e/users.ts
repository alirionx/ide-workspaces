import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { kubectl } from './kube';

// The users of the end-to-end test, created and removed by hack/e2e-users (bin/e2e-users, built by
// `make test-e2e`) with the current kubeconfig.
export interface Credentials {
  username: string;
  password: string;
}

const root = fileURLToPath(new URL('../..', import.meta.url));
const command = process.env.E2E_USERS_BIN ?? `${root}bin/e2e-users`;

// Passed from the global setup to the test workers and the teardown.
const envKey = 'E2E_USERS';
const runKey = 'E2E_RUN';

// startRun remembers the random id of this run, which names its users and template.
export function startRun(run: string): void {
  process.env[runKey] = run;
}

// templateName is the template the admin flow creates, dockerTemplateName the one of the flow of
// FP-12; hack/e2e-users deletes only names with the prefix "e2e".
export function templateName(): string {
  return `${process.env[runKey] ?? 'e2e'}t`;
}

export function dockerTemplateName(): string {
  return `${process.env[runKey] ?? 'e2e'}d`;
}

// createUsers creates local users; "name:admin" makes an admin.
export function createUsers(names: string[]): Credentials[] {
  const out = execFileSync(command, ['create', ...names], { encoding: 'utf8' });
  process.env[envKey] = out;
  return JSON.parse(out) as Credentials[];
}

export function deleteUsers(): void {
  const names = users().map((u) => u.username);
  if (names.length > 0) execFileSync(command, ['delete', ...names], { stdio: 'inherit' });
}

// adoptUser hands a user who signed up during a test over to it, so removeUser may delete the user.
export function adoptUser(username: string): void {
  kubectl('label', 'workspaceuser', username, 'ide.appscape.xyz/e2e=true');
}

export function removeUser(username: string): void {
  execFileSync(command, ['delete', username], { stdio: 'inherit' });
}

// deleteTemplates removes the templates the flows created, also after a failure.
export function deleteTemplates(): void {
  if (process.env[runKey]) {
    execFileSync(command, ['delete-template', templateName(), dockerTemplateName()], {
      stdio: 'inherit',
    });
  }
}

export function users(): Credentials[] {
  const raw = process.env[envKey];
  return raw ? (JSON.parse(raw) as Credentials[]) : [];
}
