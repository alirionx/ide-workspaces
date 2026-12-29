import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import type { Settings } from '../api/settings';
import { cidrRule, opened, risks } from '../components/settings/networks';
import { mockRoutes, type Route } from '../test/fakes';
import SettingsView from './SettingsView.vue';

const settings: Settings = {
  version: '7',
  userLimits: { value: { workspaces: 5 }, helm: {}, changed: true },
  egressBlockedCIDRs: {
    value: ['10.0.0.0/8', '169.254.0.0/16'],
    helm: ['10.0.0.0/8', '169.254.0.0/16'],
    changed: false,
  },
  containerDefaults: {
    value: { cpu: '500m', memory: '512Mi' },
    helm: { cpu: '500m', memory: '512Mi' },
    changed: false,
  },
  oidc: { enabled: true, issuer: 'https://idp.test', clientId: 'ide', displayName: 'Test IdP' },
};

const dialog = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

async function open(patch: Route = [200, settings]) {
  const fetch = mockRoutes({
    'GET /api/admin/settings': [200, settings],
    'PATCH /api/admin/settings': patch,
  });
  const wrapper = mount(SettingsView, {
    attachTo: document.body,
    global: { plugins: [createVuetify()], stubs: { RouterLink: true } },
  });
  await flushPromises();
  const sent = () =>
    fetch.mock.calls
      .filter(([, init]) => init?.method === 'PATCH')
      .map(([, init]) => JSON.parse(init?.body as string) as unknown);
  return { wrapper, sent, card: (id: string) => wrapper.get(`[data-testid="setting-${id}"]`) };
}

describe('SettingsView (FP9-F-22)', () => {
  it('shows where each value comes from and OIDC read-only', async () => {
    const { wrapper, card } = await open();
    expect(card('limits').get('[data-testid="source"]').text()).toBe('Changed here');
    expect(card('limits').get('[data-testid="helm-value"]').text()).toContain('no limits');
    expect(card('networks').get('[data-testid="source"]').text()).toBe('From the Helm values');
    expect(card('networks').find('[data-testid="reset"]').exists()).toBe(false);
    expect(wrapper.get('[data-testid="setting-oidc"]').text()).toContain('https://idp.test');
    expect(wrapper.get('[data-testid="setting-oidc"]').find('input, button').exists()).toBe(false);
  });

  it('saves the limits with the version and resets them with null', async () => {
    const { card, sent } = await open();
    expect(card('limits').get('[data-testid="save"]').attributes('disabled')).toBeDefined();
    await card('limits').get('[data-testid="limit-cpu"] input').setValue('8');
    await card('limits').get('form').trigger('submit');
    await flushPromises();
    await card('limits').get('[data-testid="reset"]').trigger('click');
    await flushPromises();
    expect(sent()).toEqual([
      { version: '7', userLimits: { workspaces: 5, cpu: '8' } },
      { version: '7', userLimits: null },
    ]);
  });

  it('adds a network without, and removes one only after a confirmation (FP9-F-21)', async () => {
    const { wrapper, card, sent } = await open();
    await card('networks').get('[data-testid="field-network"] input').setValue('192.0.2.0/24');
    await card('networks').get('[data-testid="add-network"]').trigger('click');
    await card('networks').get('form').trigger('submit');
    await flushPromises();
    expect(sent()).toHaveLength(1);

    await wrapper.get('[aria-label="Remove 169.254.0.0/16"]').trigger('click');
    await card('networks').get('form').trigger('submit');
    await flushPromises();
    expect(sent()).toHaveLength(1);
    expect(dialog('open-networks')?.textContent).toContain('169.254.0.0/16');
    expect(dialog('open-networks')?.textContent).toContain('Cloud metadata');
    const confirm = dialog('confirm-open') as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    dialog('understood')?.querySelector('input')?.click();
    await flushPromises();
    confirm.click();
    await flushPromises();
    expect(sent()[1]).toEqual({ version: '7', egressBlockedCIDRs: ['10.0.0.0/8'] });
  });

  it('shows a refused change at its setting and keeps the input', async () => {
    const { card } = await open([409, { error: 'the settings were changed in the meantime' }]);
    await card('defaults').get('[data-testid="field-default-cpu"] input').setValue('1');
    await card('defaults').get('form').trigger('submit');
    await flushPromises();
    expect(card('defaults').get('[data-testid="error"]').text()).toContain('in the meantime');
    expect(card('limits').find('[data-testid="error"]').exists()).toBe(false);
    const cpu = card('defaults').get('[data-testid="field-default-cpu"] input');
    expect((cpu.element as HTMLInputElement).value).toBe('1');
  });
});

describe('networks (FP9-F-20, FP9-F-21)', () => {
  it('checks ranges and explains what opens', () => {
    for (const ok of ['', '10.0.0.0/8', 'fc00::/7', '192.0.2.1/32'])
      expect(cidrRule(ok)).toBe(true);
    for (const bad of ['10.0.0.0', '0.0.0.0/0', '::/0', '10.0.0.0/33', '300.0.0.0/8', 'x/8']) {
      expect(cidrRule(bad)).not.toBe(true);
    }
    expect(opened(['10.0.0.0/8', 'fc00::/7'], ['fc00::/7'])).toEqual(['10.0.0.0/8']);
    expect(risks(['203.0.113.0/24'])).toEqual([]);
    expect(risks(['169.254.169.254/32'])[0]).toContain('metadata');
    expect(risks(['172.20.0.0/16'])[0]).toContain('Private');
    expect(risks(['128.0.0.0/1'])).toHaveLength(2);
    expect(risks(['fc00::/7', 'fe80::/10'])).toHaveLength(2);
  });
});
