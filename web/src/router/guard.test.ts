import { describe, expect, it } from 'vitest';
import type { Me } from '../api/auth';
import { guard, safeNext, serverRoute, type RouteInfo } from './guard';

const user: Me = {
  username: 'alice',
  role: 'user',
  authType: 'local',
  mustChangePassword: false,
  csrfToken: 'x',
};
const admin: Me = { ...user, username: 'admin', role: 'admin' };
const maintainer: Me = { ...user, username: 'mia', role: 'image-maintainer' };
const mustChange: Me = { ...admin, mustChangePassword: true };

const route = (name: string, fullPath: string, meta: RouteInfo['meta'] = {}): RouteInfo => ({
  name,
  fullPath,
  meta,
});
const home = route('home', '/');
const users = route('users', '/admin/users', { admin: true });
const login = route('login', '/login', { public: true });
const images = route('image-repos', '/images', { images: true });
const changePassword = route('change-password', '/account/password');

describe('guard (FP4-F-13)', () => {
  it.each([
    ['anonymous on home', home, null, { name: 'login', query: { next: '/' } }],
    ['anonymous on users', users, null, { name: 'login', query: { next: '/admin/users' } }],
    ['anonymous on login', login, null, true],
    ['user on home', home, user, true],
    ['user on users', users, user, { name: 'home' }],
    ['admin on users', users, admin, true],
    // FP11-F-01: image management for admins and image maintainers only.
    ['user on images', images, user, { name: 'home' }],
    ['image maintainer on images', images, maintainer, true],
    ['admin on images', images, admin, true],
    ['image maintainer on users', users, maintainer, { name: 'home' }],
    ['signed in on login', login, user, { name: 'home' }],
    [
      'password change due',
      users,
      mustChange,
      { name: 'change-password', query: { next: '/admin/users' } },
    ],
    ['password change due on its page', changePassword, mustChange, true],
    ['password change due on login', login, mustChange, true],
  ])('%s', (_, to, me, want) => {
    expect(guard(to, me)).toEqual(want);
  });
});

describe('safeNext (FP4-F-16)', () => {
  it.each([
    ['/workspaces', '/workspaces'],
    [
      '/auth/workspace?rd=https%3A%2F%2Fa-b.example',
      '/auth/workspace?rd=https%3A%2F%2Fa-b.example',
    ],
    ['//evil.example', '/'],
    ['/\\evil.example', '/'],
    ['/\tevil', '/'],
    ['https://evil.example', '/'],
    ['javascript:alert(1)', '/'],
    ['', '/'],
    [undefined, '/'],
    [['/a', '/b'], '/'],
  ])('%j → %s', (next, want) => {
    expect(safeNext(next)).toBe(want);
  });

  it('sends server routes to the browser', () => {
    expect(serverRoute('/auth/workspace?rd=x')).toBe(true);
    expect(serverRoute('/admin/users')).toBe(false);
  });
});
