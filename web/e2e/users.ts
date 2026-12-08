import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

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

export function createUsers(names: string[]): Credentials[] {
  const out = execFileSync(command, ['create', ...names], { encoding: 'utf8' });
  process.env[envKey] = out;
  return JSON.parse(out) as Credentials[];
}

export function deleteUsers(): void {
  const names = users().map((u) => u.username);
  if (names.length > 0) execFileSync(command, ['delete', ...names], { stdio: 'inherit' });
}

export function users(): Credentials[] {
  const raw = process.env[envKey];
  return raw ? (JSON.parse(raw) as Credentials[]) : [];
}
