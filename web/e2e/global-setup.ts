import { createUsers } from './users';

// Two fresh local users per run: the owner of the test workspace and a second user who must not
// enter it. A random suffix keeps runs apart; usernames allow 2-20 lowercase letters and digits.
export default function globalSetup(): void {
  const run = Math.random()
    .toString(36)
    .slice(2, 8)
    .replace(/[^a-z0-9]/g, 'x');
  createUsers([`e2e${run}a`, `e2e${run}b`]);
}
