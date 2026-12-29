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
  limits: null,
  effectiveLimits: {},
  used: { workspaces: 0, cpu: '0', memory: '0', storage: '0' },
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

describe('EditUserDialog limits (FP9-F-15)', () => {
  const settings = {
    version: '1',
    userLimits: { value: { workspaces: 3, cpu: '4' }, helm: {}, changed: true },
    egressBlockedCIDRs: { value: [], helm: [], changed: false },
    containerDefaults: { value: {}, helm: {}, changed: false },
    oidc: { enabled: false },
  };
  const using = {
    ...alice,
    effectiveLimits: { workspaces: 3, cpu: '4' },
    used: { workspaces: 2, cpu: '3', memory: '6Gi', storage: '20Gi' },
  };

  async function open(user: User) {
    const fetch = mockRoutes({
      'GET /api/admin/settings': [200, settings],
      'PATCH /api/users/alice': [200, user],
    });
    const wrapper = mount(EditUserDialog, {
      props: { user, self: false, modelValue: false },
      attachTo: document.body,
      global: { plugins: [createVuetify()] },
    });
    await wrapper.setProps({ modelValue: true });
    await flushPromises();
    const save = async () => {
      document.body.querySelector('form')?.dispatchEvent(new Event('submit'));
      await flushPromises();
      const call = fetch.mock.calls.find(([, init]) => init?.method === 'PATCH');
      return JSON.parse(call?.[1]?.body as string) as Record<string, unknown>;
    };
    return { save };
  }
  const input = (id: string) => q(id)?.querySelector('input') as HTMLInputElement;
  const type = async (id: string, value: string) => {
    input(id).value = value;
    input(id).dispatchEvent(new Event('input'));
    await flushPromises();
  };

  it('leaves the limits alone when nothing changed', async () => {
    const { save } = await open(using);
    expect(q('user-limits')?.textContent).toContain(
      'Default of the installation (3 workspaces · 4 CPU)',
    );
    expect(q('limit-cpu')).toBeNull();
    expect(await save()).not.toHaveProperty('limits');
  });

  it('prefills own limits from the default and warns below the use', async () => {
    const { save } = await open(using);
    input('limits-own').click();
    await flushPromises();
    expect(input('limit-workspaces').value).toBe('3');
    expect(input('limit-cpu').value).toBe('4');
    expect(q('limits-below-use')).toBeNull();
    await type('limit-cpu', '2');
    expect(q('limits-below-use')?.textContent).toContain('CPU: 3 in use, limit 2');
    await type('limit-workspaces', '');
    expect(await save()).toMatchObject({ limits: { cpu: '2' } });
  });

  it('returns to the default with null', async () => {
    const { save } = await open({ ...using, limits: { workspaces: 9 } });
    expect(input('limit-workspaces').value).toBe('9');
    input('limits-default').click();
    await flushPromises();
    expect(await save()).toMatchObject({ limits: null });
  });
});
