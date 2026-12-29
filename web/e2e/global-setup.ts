import { createUsers, startRun } from './users';

// Fresh local users per run: the owner of the test workspace, a second user who must not enter it,
// an admin (FP8-F-10), the user of the Docker and dotfiles flow (FP12-F-10),
// the user of the backup flow (FP14-F-14) and the one of the limits flow (FP9-F-16). A random suffix
// keeps runs apart; usernames allow 2-20 lowercase letters and digits.
export default function globalSetup(): void {
  const run = `e2e${Math.random()
    .toString(36)
    .slice(2, 8)
    .replace(/[^a-z0-9]/g, 'x')}`;
  startRun(run);
  createUsers([`${run}a`, `${run}b`, `${run}c:admin`, `${run}d`, `${run}e`, `${run}f`]);
}
