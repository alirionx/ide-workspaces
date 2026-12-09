import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import { router } from '../router';
import LoginView from './LoginView.vue';

function mockFetch(routes: Record<string, [number, unknown]>) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const [status, body] = routes[`${init?.method ?? 'GET'} ${url}`] ?? [404, {}];
      return new Response(JSON.stringify(body), { status });
    }),
  );
}

async function mountLogin() {
  const wrapper = mount(LoginView, {
    attachTo: document.body,
    global: { plugins: [createPinia(), createVuetify(), router] },
  });
  await flushPromises();
  return wrapper;
}

describe('LoginView (FP4-F-13)', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.innerHTML = '';
  });

  it('focuses the username once, without a deferred autofocus', async () => {
    mockFetch({ 'GET /api/auth/config': [200, { oidc: false }] });
    const wrapper = await mountLogin();
    const [username, password] = wrapper.findAll('input');
    expect(document.activeElement).toBe(username!.element);
    expect(username!.attributes('autofocus')).toBeUndefined();
    (password!.element as HTMLInputElement).focus();
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(document.activeElement).toBe(password!.element);
  });

  it('offers OIDC only when the server has it', async () => {
    mockFetch({ 'GET /api/auth/config': [200, { oidc: false }] });
    expect((await mountLogin()).find('[data-testid="oidc-login"]').exists()).toBe(false);

    mockFetch({ 'GET /api/auth/config': [200, { oidc: true, oidcName: 'Dex' }] });
    const wrapper = await mountLogin();
    expect(wrapper.get('[data-testid="oidc-login"]').text()).toContain('Sign in with Dex');
  });

  it('shows the server message of a failed sign-in', async () => {
    mockFetch({
      'GET /api/auth/config': [200, { oidc: false }],
      'POST /api/auth/login': [401, { error: 'invalid username or password' }],
    });
    const wrapper = await mountLogin();
    await wrapper.findAll('input')[0]!.setValue('alice');
    await wrapper.findAll('input')[1]!.setValue('wrong password!');
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    expect(wrapper.get('[data-testid="error"]').text()).toContain('invalid username or password');
  });
});
