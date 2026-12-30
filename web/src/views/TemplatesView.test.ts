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
  const input = q(id)?.querySelector<HTMLInputElement>('input:not([type=hidden])');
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
      idleTimeout: null,
      imageRepository: '',
    });
    expect(wrapper.find('[data-testid="template-rust"]').exists()).toBe(true);
  });

  it('links the image repository of the image, or warns without it (FP11-F-07)', async () => {
    const repo = (name: string, registry: string, pullCredentials: boolean) => ({
      name,
      provider: 'github',
      url: `https://github.com/acme/${name}`,
      branch: 'main',
      registry,
      workflowPath: '.github/workflows/ide-images.yaml',
      pullCredentials,
      templates: [],
      access: { ok: true },
    });
    const fetch = mockRoutes({
      'GET /api/admin/templates': [200, [tmpl('fastapi', { image: 'ghcr.io/acme/fastapi:sha-1' })]],
      'GET /api/image-repos': [
        200,
        [repo('devboxes', 'ghcr.io/acme', true), repo('other', 'gitea.example.com/x', false)],
      ],
      'PATCH /api/admin/templates/fastapi': [200, tmpl('fastapi')],
    });
    const wrapper = mountView();
    await flushPromises();

    // An existing template without the link gets it prefilled from its image.
    await wrapper.get('[data-testid="actions-fastapi"]').trigger('click');
    await flushPromises();
    document.body.querySelector<HTMLElement>('.v-list-item')?.click();
    await flushPromises();
    expect(q('field-image-repository')?.textContent).toContain('devboxes');
    expect(q('image-repository-warning')).toBeNull();

    // Cleared by hand, the dialog warns that a private image would not be pulled.
    q('field-image-repository')?.querySelector<HTMLElement>('.v-field__clearable i')?.click();
    await flushPromises();
    expect(q('image-repository-warning')?.textContent).toContain('registry of devboxes');

    // A changed image in that registry fills the empty link again.
    await type('field-image', 'ghcr.io/acme/fastapi:1.0.0');
    await flushPromises();
    expect(q('image-repository-warning')).toBeNull();
    q('save-template')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/admin/templates/fastapi')).toMatchObject({
      image: 'ghcr.io/acme/fastapi:1.0.0',
      imageRepository: 'devboxes',
    });
  });

  it('offers the images of a chosen repository and pins them (FP11-F-06)', async () => {
    const reference = (name: string) => `ghcr.io/acme/${name}`;
    const digest = `${reference('python')}:1.2.0@sha256:${'a'.repeat(64)}`;
    const fetch = mockRoutes({
      'GET /api/admin/templates': [200, []],
      'POST /api/admin/templates': [201, tmpl('python')],
      'GET /api/image-repos': [
        200,
        [
          { name: 'devboxes', registry: 'ghcr.io/acme', pullCredentials: true, templates: [] },
          { name: 'other', registry: 'gitea.example.com/x', pullCredentials: false, templates: [] },
        ],
      ],
      'GET /api/image-repos/devboxes/images': [
        200,
        {
          images: [
            { name: 'python', version: '1.2.0', features: 1, reference: reference('python') },
            {
              name: 'go',
              version: '1.0.0',
              features: 0,
              reference: reference('go'),
              lastBuild: { state: 'failed' },
            },
          ],
          registry: 'ghcr.io/acme',
          defaultBaseImage: '',
        },
      ],
      'GET /api/image-repos/devboxes/images/python/digest?version=1.2.0': [
        200,
        { version: '1.2.0', digest: 'sha256:a', image: digest, imageRepository: 'devboxes' },
      ],
      'GET /api/image-repos/devboxes/images/go/digest?version=1.0.0': [
        404,
        { error: { code: 'notFound', message: 'go 1.0.0 is not in the registry' } },
      ],
    });
    mountView();
    await flushPromises();
    q('new-template')?.click();
    await flushPromises();

    // The optional repository comes first.
    const repoField = q('field-image-repository')!;
    expect(repoField.textContent).toContain('Image repository (optional)');
    expect(
      repoField.compareDocumentPosition(q('field-image')!) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();

    const open = async (id: string) => {
      q(id)
        ?.querySelector('.v-field')
        ?.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
      await flushPromises();
    };
    const imageInput = () =>
      q('field-image')?.querySelector<HTMLInputElement>('input:not([type=hidden])');
    await open('field-image-repository');
    [...document.body.querySelectorAll<HTMLElement>('.v-list-item')]
      .find((i) => i.textContent?.includes('devboxes'))
      ?.click();
    await flushPromises();

    // A version that is not in the registry is refused.
    await open('field-image');
    expect(q('image-choice-go')?.textContent).toContain('last build failed');
    q('image-choice-go')?.click();
    await flushPromises();
    expect(q('field-image')?.textContent).toContain('go 1.0.0 cannot be used');
    expect(imageInput()?.value).toBe('');

    await open('field-image');
    q('image-choice-python')?.click();
    await flushPromises();
    expect(q('field-image')?.querySelector('[aria-expanded="true"]')).toBeNull();
    expect(imageInput()?.value).toBe(digest);

    await type('field-template-name', 'python');
    await type('field-display-name', 'Python');
    q('save-template')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/admin/templates')).toMatchObject({
      image: digest,
      imageRepository: 'devboxes',
    });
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
