import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import type { User } from '../../api/users';
import { mockRoutes } from '../../test/fakes';
import EditUserDialog from './EditUserDialog.vue';

const alice: User = {
  username: 'alice',
  role: 'user',
  authType: 'local',
  disabled: false,
  mustChangePassword: false,
  namespaceReady: true,
  createdAt: '2026-12-01T00:00:00Z',
};

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('EditUserDialog (FP13-F-03)', () => {
  it("shows the hosts of the user's Git credentials read-only", async () => {
    mockRoutes({
      'GET /api/admin/users/alice/git-credentials': [
        200,
        {
          enabled: true,
          credentials: [
            { host: 'github.com', username: 'alice-gh', updatedAt: '2026-12-23T09:00:00Z' },
          ],
        },
      ],
    });
    const wrapper = mount(EditUserDialog, {
      props: { user: alice, self: false, modelValue: false },
      attachTo: document.body,
      global: { plugins: [createVuetify()] },
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    const section = q('user-git-credentials');
    expect(section?.textContent).toContain('github.com (alice-gh)');
    expect(section?.textContent).toContain('Only alice can change them');
    expect(section?.querySelector('input, button')).toBeNull();
  });

  it('leaves the section out when Git credentials are off or cannot be read', async () => {
    mockRoutes({});
    const wrapper = mount(EditUserDialog, {
      props: { user: alice, self: false, modelValue: false },
      attachTo: document.body,
      global: { plugins: [createVuetify()] },
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    expect(q('user-git-credentials')).toBeNull();
  });
});
