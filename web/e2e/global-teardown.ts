import { deleteTemplate, deleteUsers } from './users';

// Removes the test's users with their workspaces, volumes and namespaces, and the admin flow's
// template, also after a failure.
export default function globalTeardown(): void {
  try {
    deleteUsers();
  } finally {
    deleteTemplate();
  }
}
