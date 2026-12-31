import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createMemoryHistory, createRouter } from 'vue-router';
import { createVuetify } from 'vuetify';
import type { OidcSetting, OidcValues, Settings } from '../api/settings';
import { cidrRule, opened, risks } from '../components/settings/networks';
import {
  differences,
  domainsRule,
  fromForm,
  issuerRule,
  secretKept,
  signedOut,
  toForm,
} from '../components/settings/oidc';
import { mockRoutes, type Route } from '../test/fakes';
import SettingsView from './SettingsView.vue';

const idp: OidcValues = {
  enabled: true,
  issuer: 'https://idp.test',
  clientId: 'ide',
  displayName: 'Test IdP',
  scopes: [],
  groupsClaim: 'groups',
  allowedDomains: ['example.org'],
  allowedGroups: [],
  caCertificate: '',
};
const oidc: OidcSetting = {
  value: idp,
  helm: idp,
  changed: false,
  clientSecretSet: true,
  redirectUri: 'https://app.ide.test/auth/oidc/callback',
  users: [
    { username: 'dave', issuer: 'https://idp.test' },
    { username: 'olga', issuer: 'https://old.test' },
  ],
  localAdmin: true,
};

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
  oidc,
};

const dialog = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

async function open(
  patch: Route = [200, settings],
  got = settings,
  test: Route = [404],
  path = '/',
) {
  const fetch = mockRoutes({
    'GET /api/admin/settings': [200, got],
    'POST /api/admin/settings/oidc/test': test,
    'PATCH /api/admin/settings': patch,
  });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: SettingsView },
      { path: '/users', name: 'users', component: { template: '<div />' } },
    ],
  });
  await router.push(path);
  const wrapper = mount(SettingsView, {
    attachTo: document.body,
    global: { plugins: [createVuetify(), router] },
  });
  await flushPromises();
  const sent = () =>
    fetch.mock.calls
      .filter(([, init]) => init?.method === 'PATCH')
      .map(([, init]) => JSON.parse(init?.body as string) as unknown);
  return {
    wrapper,
    router,
    sent,
    card: (id: string) => wrapper.get(`[data-testid="setting-${id}"]`),
  };
}

describe('SettingsView (FP9-F-22)', () => {
  it('shows where each value comes from', async () => {
    const { card } = await open();
    expect(card('limits').get('[data-testid="source"]').text()).toBe('Changed here');
    expect(card('limits').get('[data-testid="helm-value"]').text()).toContain('no limits');
    expect(card('networks').get('[data-testid="source"]').text()).toBe('From the Helm values');
    expect(card('networks').find('[data-testid="reset"]').exists()).toBe(false);
    expect(card('oidc').get('[data-testid="helm-value"]').text()).toContain('https://idp.test');
  });

  it('has a tab per topic, keeps unsaved input and marks its tab (FP9-F-22)', async () => {
    const { wrapper, router, card } = await open(undefined, undefined, undefined, '/?tab=sso');
    const tab = (id: string) => wrapper.get(`[data-testid="tab-${id}"]`);
    const hidden = (id: string) =>
      (wrapper.get(`[data-testid="panel-${id}"]`).element as HTMLElement).style.display === 'none';
    // The address names the tab, e.g. after a reload.
    expect([hidden('limits'), hidden('networks'), hidden('sso')]).toEqual([true, true, false]);
    await card('oidc').get('[data-testid="oidc-name"] input').setValue('Login');
    expect(tab('sso').find('.v-badge').exists()).toBe(true);

    await tab('limits').trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.query.tab).toBe('limits');
    expect([hidden('limits'), hidden('sso')]).toEqual([false, true]);
    expect(tab('limits').find('.v-badge').exists()).toBe(false);
    await card('limits').get('[data-testid="limit-cpu"] input').setValue('8');
    expect(tab('limits').find('.v-badge').exists()).toBe(true);
    const name = card('oidc').get('[data-testid="oidc-name"] input').element as HTMLInputElement;
    expect(name.value).toBe('Login');
  });

  it('opens the limits for an unknown tab', async () => {
    const { wrapper } = await open(undefined, undefined, undefined, '/?tab=nothing');
    expect(wrapper.get('[data-testid="tab-limits"]').attributes('aria-selected')).toBe('true');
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

const oidcOff: OidcValues = {
  ...idp,
  enabled: false,
  issuer: '',
  clientId: '',
  allowedDomains: [],
};
const withOidc = (o: Partial<OidcSetting>): Settings => ({ ...settings, oidc: { ...oidc, ...o } });

describe('OIDC settings (FP17-F-14)', () => {
  it('previews a change with the users it signs out, and sends it after the confirmation (FP17-F-15)', async () => {
    const off = withOidc({ value: { ...idp, enabled: false }, changed: true });
    const { card, sent } = await open([200, off]);
    expect(card('oidc').get('[data-testid="save"]').attributes('disabled')).toBeDefined();
    await card('oidc').get('[data-testid="oidc-enabled"] input').setValue(false);
    await card('oidc').get('form').trigger('submit');
    await flushPromises();
    expect(sent()).toHaveLength(0);
    expect(dialog('oidc-signed-out')?.textContent).toContain('dave');
    expect(dialog('oidc-signed-out')?.textContent).not.toContain('olga');
    expect(dialog('oidc-lockout')).toBeNull();
    dialog('oidc-confirm')?.click();
    await flushPromises();
    expect(sent()).toEqual([{ version: '7', oidc: { ...idp, enabled: false, clientSecret: '' } }]);
    expect(card('oidc').get('[data-testid="source"]').text()).toBe('Changed here');
    expect(card('oidc').find('[data-testid="oidc-saved"]').exists()).toBe(false);
  });

  it('asks for the client secret of another issuer and forgets it after saving (FP17-F-06)', async () => {
    const { wrapper, card, sent } = await open([200, withOidc({ changed: true })]);
    const save = () => card('oidc').get('[data-testid="save"]').attributes('disabled');
    const secret = () => card('oidc').get('[data-testid="oidc-client-secret"] input');
    await card('oidc').get('[data-testid="oidc-issuer"] input').setValue('https://new.test/');
    expect(save()).toBeDefined();
    await secret().setValue('new-secret');
    expect(save()).toBeUndefined();
    await card('oidc').get('form').trigger('submit');
    await flushPromises();
    expect(dialog('oidc-preview')?.textContent).toContain('replaced');
    expect(dialog('oidc-preview')?.textContent).toContain('new, empty account');
    expect(dialog('oidc-preview')?.textContent).not.toContain('new-secret');
    dialog('oidc-confirm')?.click();
    await flushPromises();
    expect(sent()[0]).toMatchObject({
      oidc: { issuer: 'https://new.test/', clientSecret: 'new-secret' },
    });
    expect((secret().element as HTMLInputElement).value).toBe('');
    expect(wrapper.get('[data-testid="oidc-saved"]').text()).toContain('private window');
  });

  it('resets to the Helm value after a preview', async () => {
    const got = withOidc({ helm: oidcOff, changed: true });
    const { card, sent } = await open([200, withOidc({ value: oidcOff, helm: oidcOff })], got);
    await card('oidc').get('[data-testid="reset"]').trigger('click');
    await flushPromises();
    expect(dialog('oidc-preview')?.textContent).toContain('removed');
    expect(sent()).toHaveLength(0);
    dialog('oidc-confirm')?.click();
    await flushPromises();
    expect(sent()).toEqual([{ version: '7', oidc: null }]);
  });

  it('warns without a local admin and without a restriction (FP17-F-16)', async () => {
    const got = withOidc({ value: { ...idp, allowedDomains: [] }, localAdmin: false });
    const { card } = await open([200, got], got);
    expect(card('oidc').find('[data-testid="oidc-no-local-admin"]').exists()).toBe(true);
    expect(card('oidc').find('[data-testid="oidc-unrestricted"]').exists()).toBe(true);
    await card('oidc').get('[data-testid="oidc-enabled"] input').setValue(false);
    await card('oidc').get('form').trigger('submit');
    await flushPromises();
    expect(dialog('oidc-lockout')).not.toBeNull();
  });

  it('tests the entered provider and drops the result with another issuer (FP17-F-11)', async () => {
    const answer = { ok: false, message: 'the certificate of the provider is not trusted' };
    const { card } = await open(undefined, undefined, [200, answer]);
    const result = '[data-testid="oidc-test-result"]';
    await card('oidc').get('[data-testid="oidc-test"]').trigger('click');
    await flushPromises();
    expect(card('oidc').get(result).text()).toContain('not trusted');
    await card('oidc').get('[data-testid="oidc-issuer"] input').setValue('https://new.test');
    expect(card('oidc').find(result).exists()).toBe(false);
  });

  it('keeps unsaved input when another setting is saved', async () => {
    const { card } = await open();
    const name = () => card('oidc').get('[data-testid="oidc-name"] input');
    await name().setValue('Login');
    await card('limits').get('[data-testid="limit-cpu"] input').setValue('8');
    await card('limits').get('form').trigger('submit');
    await flushPromises();
    expect((name().element as HTMLInputElement).value).toBe('Login');
  });

  it('has helpers for the form', () => {
    for (const ok of ['', 'https://idp.test', 'https://idp.test:8443/realms/a/'])
      expect(issuerRule(ok)).toBe(true);
    for (const bad of [
      'http://idp.test',
      'idp.test',
      'https://',
      'https://u@idp.test',
      'https://i.test?x',
    ])
      expect(issuerRule(bad)).not.toBe(true);
    expect(domainsRule(['example.org', 'Corp.Example.org'])).toBe(true);
    expect(domainsRule(['@example.org'])).toContain('@example.org');
    expect(secretKept(oidc, ' https://idp.test ')).toBe(true);
    expect(secretKept(oidc, 'https://idp.test/')).toBe(false);
    expect(secretKept({ ...oidc, value: oidcOff, helm: oidcOff }, '')).toBe(false);
    expect(fromForm({ ...toForm(idp), displayName: ' ', groupsClaim: '' })).toEqual({
      ...idp,
      displayName: 'Single sign-on',
    });
    expect(signedOut(oidc, { ...idp, clientId: 'other' })).toEqual([]);
    expect(differences(idp, { ...idp, caCertificate: 'PEM' }, 'replaced')).toEqual([
      { label: 'CA certificate', before: 'none', after: 'set' },
      { label: 'Client secret', before: 'not shown', after: 'replaced' },
    ]);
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
