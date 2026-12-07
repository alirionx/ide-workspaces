import { mount, flushPromises } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import BackendStatus from './BackendStatus.vue';

describe('BackendStatus (FP0-F-03)', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('shows "Backend: OK" when the backend answers', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({ status: 'ok', version: 'dev' }))),
    );
    const wrapper = mount(BackendStatus, { global: { plugins: [createPinia(), createVuetify()] } });
    await flushPromises();
    expect(wrapper.get('[data-testid="backend-status"]').text()).toContain('Backend: OK');
  });
});
