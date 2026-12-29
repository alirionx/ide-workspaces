import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import type { User } from '../api/users';
import UsersView from './UsersView.vue';

const base = {
  authType: 'local',
  namespaceReady: true,
  mustChangePassword: false,
  createdAt: '',
  limits: null,
  effectiveLimits: { workspaces: 5 },
  used: { workspaces: 6, cpu: '1500m', memory: '2Gi', storage: '30Gi' },
};
const users: User[] = [
  { ...base, username: 'alice', role: 'user', disabled: true } as User,
  { ...base, username: 'admin', role: 'admin', disabled: false, mustChangePassword: true } as User,
  { ...base, username: 'mia', role: 'image-maintainer', disabled: false } as User,
];

describe('UsersView (FP4-F-12)', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('lists the users with their status', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify(users))),
    );
    const wrapper = mount(UsersView, { global: { plugins: [createPinia(), createVuetify()] } });
    await flushPromises();
    const table = wrapper.get('[data-testid="users-table"]').text();
    expect(table).toContain('alice');
    expect(table).toContain('Disabled');
    expect(table).toContain('Admin');
    expect(table).toContain('Image maintainer'); // FP11-F-01
    expect(table).toContain('Password change due');
    // FP9-F-15
    const use = wrapper.get('[data-testid="use-alice"]');
    expect(use.text()).toContain('Workspaces 6 of 5');
    expect(use.text()).toContain('CPU 1.5');
    expect(use.get('.text-error').text()).toContain('Workspaces');
  });

  it('shows a translated error with the original as details', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              error: 'listing the users failed; try again',
              details: 'dial tcp: refused',
            }),
            { status: 500 },
          ),
      ),
    );
    const wrapper = mount(UsersView, { global: { plugins: [createPinia(), createVuetify()] } });
    await flushPromises();
    const error = wrapper.get('[data-testid="error"]');
    expect(error.text()).toContain('listing the users failed');
    expect(error.text()).not.toContain('dial tcp');
    await error.get('button').trigger('click');
    expect(error.text()).toContain('dial tcp: refused');
  });
});
