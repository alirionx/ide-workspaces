import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { nextTick } from 'vue';
import { createVuetify } from 'vuetify';
import type { AdminTemplate } from '../api/templates';
import { mockRoutes } from '../test/fakes';
import TemplatesView from './TemplatesView.vue';

function tmpl(name: string, over: Partial<AdminTemplate> = {}): AdminTemplate {
  return {
    name,
    displayName: name.toUpperCase(),
    image: `ghcr.io/org/${name}:1`,
    defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
    limits: { cpu: '4', memory: '8Gi', storage: '50Gi' },
    deprecated: false,
    env: [],
    managedByHelm: false,
    workspaces: 0,
    createdAt: '2026-12-08T10:00:00Z',
    ...over,
  };
}

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

function bodyOf(fetch: ReturnType<typeof mockRoutes>, method: string, url: string): unknown {
  const call = fetch.mock.calls.find(([u, init]) => u === url && init?.method === method);
  return call ? JSON.parse(call[1]?.body as string) : undefined;
}

async function type(id: string, value: string): Promise<void> {
  const input = q(id)?.querySelector('input');
  if (!input) throw new Error(`no input ${id}`);
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await nextTick();
}

function mountView() {
  return mount(TemplatesView, {
    attachTo: document.body,
    global: { plugins: [createPinia(), createVuetify()] },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('TemplatesView (FP8-F-07 to FP8-F-09)', () => {
  it('shows source, usage and the actions each template allows', async () => {
    mockRoutes({
      'GET /api/admin/templates': [
        200,
        [
          tmpl('base', { managedByHelm: true, workspaces: 3 }),
          tmpl('python', { workspaces: 2 }),
          tmpl('go', { deprecated: true }),
        ],
      ],
    });
    const wrapper = mountView();
    await flushPromises();

    expect(wrapper.text()).toContain('Managed by Helm');
    // The chart's templates are read-only (FP8-F-08).
    expect(wrapper.find('[data-testid="actions-base"]').exists()).toBe(false);

    await wrapper.get('[data-testid="actions-python"]').trigger('click');
    await flushPromises();
    expect(q('deprecate')).not.toBeNull();
    expect(q('delete')?.classList).toContain('v-list-item--disabled');
    expect(q('delete')?.textContent).toContain('Used by 2 workspace(s)');
  });

  it('deprecates, restores and deletes an unused template', async () => {
    const fetch = mockRoutes({
      'GET /api/admin/templates': [200, [tmpl('go')]],
      'PATCH /api/admin/templates/go': [200, tmpl('go', { deprecated: true })],
      'DELETE /api/admin/templates/go': [204],
    });
    const wrapper = mountView();
    await flushPromises();

    await wrapper.get('[data-testid="actions-go"]').trigger('click');
    await flushPromises();
    q('deprecate')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/admin/templates/go')).toEqual({ deprecated: true });
    expect(wrapper.find('[data-testid="deprecated"]').exists()).toBe(true);

    await wrapper.get('[data-testid="actions-go"]').trigger('click');
    await flushPromises();
    q('delete')?.click();
    await flushPromises();
    q('confirm-delete-template')?.click();
    await flushPromises();
    expect(fetch).toHaveBeenCalledWith(
      '/api/admin/templates/go',
      expect.objectContaining({ method: 'DELETE' }),
    );
    expect(wrapper.find('[data-testid="template-go"]').exists()).toBe(false);
  });

  it('creates a template with environment variables', async () => {
    const fetch = mockRoutes({
      'GET /api/admin/templates': [200, []],
      'POST /api/admin/templates': [201, tmpl('rust', { env: [{ name: 'TZ', value: 'UTC' }] })],
    });
    const wrapper = mountView();
    await flushPromises();

    q('new-template')?.click();
    await flushPromises();
    expect(q('save-template')?.classList).toContain('v-btn--disabled');
    await type('field-template-name', 'rust');
    await type('field-display-name', 'Rust');
    await type('field-image', 'ghcr.io/org/devbox-rust:1.85');
    await type('field-limit-cpu', '8');
    q('add-env')?.click();
    await nextTick();
    await type('env-name-0', 'TZ');
    await type('env-value-0', 'UTC');
    q('add-env')?.click(); // an empty row is dropped
    await nextTick();
    q('save-template')?.click();
    await flushPromises();

    expect(bodyOf(fetch, 'POST', '/api/admin/templates')).toEqual({
      name: 'rust',
      displayName: 'Rust',
      description: '',
      image: 'ghcr.io/org/devbox-rust:1.85',
      defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
      limits: { cpu: '8', memory: '8Gi', storage: '50Gi' },
      env: [{ name: 'TZ', value: 'UTC' }],
      deprecated: false,
      docker: null,
    });
    expect(wrapper.find('[data-testid="template-rust"]').exists()).toBe(true);
  });

  it('enables Docker with its resources and shows it (FP12-F-01)', async () => {
    const docker = { cpu: '3', memory: '4Gi' };
    const fetch = mockRoutes({
      'GET /api/admin/templates': [200, [tmpl('go')]],
      'PATCH /api/admin/templates/go': [200, tmpl('go', { docker })],
    });
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.find('[data-testid="docker"]').exists()).toBe(false);

    await wrapper.get('[data-testid="actions-go"]').trigger('click');
    await flushPromises();
    document.body.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    expect(q('field-docker-cpu')).toBeNull();
    q('field-docker')?.querySelector('input')?.click();
    await nextTick();
    await type('field-docker-cpu', '3');
    q('save-template')?.click();
    await flushPromises();

    expect(bodyOf(fetch, 'PATCH', '/api/admin/templates/go')).toMatchObject({ docker });
    expect(wrapper.find('[data-testid="docker"]').exists()).toBe(true);
  });

  it('shows the refusal of the server in the dialog', async () => {
    mockRoutes({
      'GET /api/admin/templates': [200, [tmpl('python')]],
      'PATCH /api/admin/templates/python': [
        422,
        { error: 'the default cpu 6 exceeds the limit 4', code: 'invalid' },
      ],
    });
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('[data-testid="actions-python"]').trigger('click');
    await flushPromises();
    document.body.querySelector<HTMLElement>('.v-overlay--active .v-list-item')?.click();
    await flushPromises();
    await type('field-default-cpu', '6');
    q('save-template')?.click();
    await flushPromises();
    expect(q('template-dialog')?.textContent).toContain('exceeds the limit 4');
  });
});
