// Navigation rules of the SPA, kept free of Vue so they are easy to test. They only decide what the
// app shows; the backend checks every request on its own (hard rule 5).
import type { Me } from '../api/auth';

export interface RouteInfo {
  name?: string | symbol | null;
  fullPath: string;
  meta: { public?: boolean; admin?: boolean; images?: boolean };
}

export type GuardResult = true | { name: string; query?: Record<string, string> };

export function guard(to: RouteInfo, me: Me | null): GuardResult {
  if (to.meta.public) {
    // The sign-in page is pointless while signed in.
    if (to.name === 'login' && me && !me.mustChangePassword) return { name: 'home' };
    return true;
  }
  if (!me) return { name: 'login', query: { next: to.fullPath } };
  if (me.mustChangePassword && to.name !== 'change-password') {
    return { name: 'change-password', query: { next: to.fullPath } };
  }
  if (to.meta.admin && me.role !== 'admin') return { name: 'home' };
  // Image management is for admins and image maintainers (FP11-F-01).
  if (to.meta.images && me.role !== 'admin' && me.role !== 'image-maintainer') {
    return { name: 'home' };
  }
  return true;
}

// safeNext accepts only a path on this host as the target after sign-in (FP4-F-16): it must start
// with exactly one "/" and contain no backslash or control character.
export function safeNext(next: unknown): string {
  if (typeof next !== 'string' || !next.startsWith('/') || next.startsWith('//')) return '/';
  // eslint-disable-next-line no-control-regex
  if (/[\\\u0000-\u001f\u007f]/.test(next)) return '/';
  return next;
}

// serverRoute reports targets the backend serves, such as the workspace access check: the browser
// must load them as a page, not through the SPA's router.
export function serverRoute(path: string): boolean {
  return path.startsWith('/auth/') || path.startsWith('/api/');
}
