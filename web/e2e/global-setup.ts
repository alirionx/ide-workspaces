import { createUsers, startRun } from './users';

// Fresh local users per run: the owner of the test workspace, a second user who must not enter it,
// and an admin (FP8-F-10). A random suffix keeps runs apart; usernames allow 2-20 lowercase
// letters and digits.
export default function globalSetup(): void {
  const run = `e2e${Math.random()
    .toString(36)
    .slice(2, 8)
    .replace(/[^a-z0-9]/g, 'x')}`;
  startRun(run);
  createUsers([`${run}a`, `${run}b`, `${run}c:admin`]);
}
