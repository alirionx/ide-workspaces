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
const mustChange: Me = { ...admin, mustChangePassword: true };

const route = (name: string, fullPath: string, meta: RouteInfo['meta'] = {}): RouteInfo => ({
  name,
  fullPath,
  meta,
});
const home = route('home', '/');
const users = route('users', '/admin/users', { admin: true });
const login = route('login', '/login', { public: true });
const changePassword = route('change-password', '/account/password');

describe('guard (FP4-F-13)', () => {
  it.each([
    ['anonymous on home', home, null, { name: 'login', query: { next: '/' } }],
    ['anonymous on users', users, null, { name: 'login', query: { next: '/admin/users' } }],
    ['anonymous on login', login, null, true],
    ['user on home', home, user, true],
    ['user on users', users, user, { name: 'home' }],
    ['admin on users', users, admin, true],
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
