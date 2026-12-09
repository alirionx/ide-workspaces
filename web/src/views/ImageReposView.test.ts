import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { nextTick } from 'vue';
import { createRouter, createMemoryHistory } from 'vue-router';
import { createVuetify } from 'vuetify';
import type { ImageRepo } from '../api/images';
import { mockRoutes } from '../test/fakes';
import ImageReposView from './ImageReposView.vue';

function repo(name: string, over: Partial<ImageRepo> = {}): ImageRepo {
  return {
    name,
    provider: 'github',
    url: `https://github.com/acme/${name}`,
    branch: 'main',
    registry: 'ghcr.io/acme',
    workflowPath: '.github/workflows/ide-images.yaml',
    pullCredentials: false,
    templates: [],
    ...over,
  };
}

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

function bodyOf(fetch: ReturnType<typeof mockRoutes>, method: string, url: string): unknown {
  const calls = fetch.mock.calls.filter(([u, init]) => u === url && init?.method === method);
  const call = calls.at(-1);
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
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/images', name: 'image-repos', component: ImageReposView },
      { path: '/images/:repo', name: 'image-repo', component: { template: '<div />' } },
    ],
  });
  return mount(ImageReposView, {
    attachTo: document.body,
    global: { plugins: [createPinia(), createVuetify(), router] },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('ImageReposView (FP11-F-02, FP11-F-08)', () => {
  it('lists repositories and refuses to unlink one in use', async () => {
    mockRoutes({
      'GET /api/image-repos': [200, [repo('devboxes', { templates: ['python'] })]],
    });
    const wrapper = mountView();
    await flushPromises();
    expect(wrapper.text()).toContain('ghcr.io/acme');
    expect(wrapper.text()).toContain('python');

    await wrapper.get('[data-testid="actions-devboxes"]').trigger('click');
    await flushPromises();
    expect(q('unlink')?.classList).toContain('v-list-item--disabled');
    expect(q('unlink')?.textContent).toContain('Used by the template(s) python');
  });

  it('unlinks an unused repository', async () => {
    const fetch = mockRoutes({
      'GET /api/image-repos': [200, [repo('spare')]],
      'DELETE /api/image-repos/spare': [204],
    });
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('[data-testid="actions-spare"]').trigger('click');
    await flushPromises();
    q('unlink')?.click();
    await flushPromises();
    q('confirm-unlink')?.click();
    await flushPromises();
    expect(fetch).toHaveBeenCalledWith(
      '/api/image-repos/spare',
      expect.objectContaining({ method: 'DELETE' }),
    );
    expect(wrapper.find('[data-testid="repo-spare"]').exists()).toBe(false);
  });

  it('checks the access, links a Gitea repository and reports the bootstrap', async () => {
    const linked = repo('gitea-images', {
      provider: 'gitea',
      url: 'https://git.example.org/acme/images',
      registry: 'git.example.org/acme',
      bootstrap: [
        { path: '.gitea/workflows/ide-images.yaml', action: 'created', url: 'https://c/1' },
        { path: 'images/README.md', action: 'unchanged' },
      ],
    });
    const fetch = mockRoutes({
      'GET /api/image-repos': [200, []],
      'POST /api/image-repos': [201, linked],
    });
    const wrapper = mountView();
    await flushPromises();

    q('link-repo')?.click();
    await flushPromises();
    expect(q('save-repo')?.classList).toContain('v-btn--disabled');
    await type('field-repo-name', 'gitea-images');
    q('field-provider')?.querySelectorAll<HTMLElement>('button')[1]?.click();
    await nextTick();
    await type('field-repo-url', 'https://git.example.org/acme/images');
    await type('field-token', 'repo-token');
    // Gitea needs the registry push credentials.
    expect(q('save-repo')?.classList).toContain('v-btn--disabled');
    await type('field-registry-user', 'ci');
    await type('field-registry-token', 'push-token');
    // User and token of the pull credentials go together.
    await type('field-pull-user', 'reader');
    expect(q('save-repo')?.classList).toContain('v-btn--disabled');
    await type('field-pull-token', 'pull-token');

    q('check-access')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/image-repos')).toMatchObject({ dryRun: true });

    q('save-repo')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/image-repos')).toEqual({
      name: 'gitea-images',
      provider: 'gitea',
      url: 'https://git.example.org/acme/images',
      branch: 'main',
      token: 'repo-token',
      registryUser: 'ci',
      registryToken: 'push-token',
      pullUser: 'reader',
      pullToken: 'pull-token',
      dryRun: false,
    });
    expect(q('linked')?.textContent).toContain('.gitea/workflows/ide-images.yaml committed');
    expect(q('linked')?.textContent).toContain('images/README.md already up to date');
    expect(wrapper.find('[data-testid="repo-gitea-images"]').exists()).toBe(true);
  });

  it('keeps stored tokens when settings change and removes pull credentials', async () => {
    const devboxes = repo('devboxes', { pullCredentials: true });
    const fetch = mockRoutes({
      'GET /api/image-repos': [200, [devboxes]],
      'PATCH /api/image-repos/devboxes': [
        200,
        { ...devboxes, branch: 'images', pullCredentials: false },
      ],
    });
    const wrapper = mountView();
    await flushPromises();
    await wrapper.get('[data-testid="actions-devboxes"]').trigger('click');
    await flushPromises();
    document.body.querySelector<HTMLElement>('.v-overlay--active .v-list-item')?.click();
    await flushPromises();

    await type('field-branch', 'images');
    q('field-remove-pull')?.querySelector('input')?.click();
    await nextTick();
    q('save-repo')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/image-repos/devboxes')).toEqual({
      branch: 'images',
      removePullCredentials: true,
      dryRun: false,
    });
  });
});
