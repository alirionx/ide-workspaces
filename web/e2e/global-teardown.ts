import { deleteUsers } from './users';

// Removes the test's users with their workspaces, volumes and namespaces, also after a failure.
export default function globalTeardown(): void {
  deleteUsers();
}
