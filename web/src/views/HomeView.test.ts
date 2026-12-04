import { mount, flushPromises } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import HomeView from './HomeView.vue';

describe('HomeView (FP0-F-03)', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('shows "Backend: OK" when the backend answers', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({ status: 'ok', version: 'dev' }))),
    );
    const wrapper = mount(HomeView, { global: { plugins: [createPinia(), createVuetify()] } });
    await flushPromises();
    expect(wrapper.get('[data-testid="backend-status"]').text()).toContain('Backend: OK');
  });
});
