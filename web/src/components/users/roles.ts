import type { Role } from '../../api/auth';

// The roles of a user and how the UI names them (FP4-F-12, FP11-F-01).
export const roleItems: { title: string; value: Role }[] = [
  { title: 'User', value: 'user' },
  { title: 'Image maintainer', value: 'image-maintainer' },
  { title: 'Admin', value: 'admin' },
];

export const roleHint =
  'Image maintainers also manage image repositories and images; admins manage users, templates and images and may open every workspace. Default: User.';

export function roleTitle(role: Role): string {
  return roleItems.find((r) => r.value === role)?.title ?? role;
}
