import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { nextTick } from 'vue';
import { createRouter, createMemoryHistory } from 'vue-router';
import { createVuetify } from 'vuetify';
import type { Me } from '../api/auth';
import { useAuthStore } from '../stores/auth';
import { mockRoutes } from '../test/fakes';
import AccountView from './AccountView.vue';

const me: Me = {
  username: 'alice',
  displayName: 'Alice',
  role: 'user',
  authType: 'local',
  mustChangePassword: false,
  csrfToken: 'csrf',
};
const dotfiles = 'https://github.com/alice/dotfiles.git';

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

async function type(id: string, value: string): Promise<void> {
  const input = q(id)?.querySelector('input');
  if (!input) throw new Error(`no input ${id}`);
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await nextTick();
}

function mountView(current: Me) {
  const pinia = createPinia();
  setActivePinia(pinia);
  useAuthStore().setMe(current);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: AccountView },
      { path: '/account/password', name: 'change-password', component: AccountView },
    ],
  });
  return mount(AccountView, {
    attachTo: document.body,
    global: { plugins: [pinia, router, createVuetify()] },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('AccountView (FP12-F-08)', () => {
  it('saves the dotfiles repository through PATCH /api/me', async () => {
    const fetch = mockRoutes({
      'PATCH /api/me': [200, { ...me, dotfilesRepo: dotfiles }],
    });
    const wrapper = mountView(me);
    await flushPromises();
    expect(q('account-username')?.textContent).toBe('alice');
    expect(q('save-dotfiles')?.classList).toContain('v-btn--disabled');

    await type('field-dotfiles', 'http://github.com/alice/dotfiles');
    expect(q('save-dotfiles')?.classList).toContain('v-btn--disabled');
    await type('field-dotfiles', ` ${dotfiles}`);
    await wrapper.get('form').trigger('submit');
    await flushPromises();

    const call = fetch.mock.calls.find(([u]) => u === '/api/me');
    expect(JSON.parse(call?.[1]?.body as string)).toEqual({ dotfilesRepo: dotfiles });
    expect(useAuthStore().me?.dotfilesRepo).toBe(dotfiles);
    expect(q('saved')).not.toBeNull();
  });

  it('clears the setting and shows the refusal of the server', async () => {
    const fetch = mockRoutes({
      'PATCH /api/me': [
        422,
        { error: 'the dotfiles repository must be an https:// URL', code: 'invalid' },
      ],
    });
    const wrapper = mountView({ ...me, dotfilesRepo: dotfiles });
    await flushPromises();
    expect(q('field-dotfiles')?.querySelector('input')?.value).toBe(dotfiles);
    await type('field-dotfiles', '');
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    const call = fetch.mock.calls.find(([u]) => u === '/api/me');
    expect(JSON.parse(call?.[1]?.body as string)).toEqual({ dotfilesRepo: '' });
    expect(wrapper.text()).toContain('must be an https:// URL');
  });
});
