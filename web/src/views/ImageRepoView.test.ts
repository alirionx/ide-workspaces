import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { createVuetify } from 'vuetify';
import type { Role } from '../api/auth';
import type { Build, Image, ImageList, ImageRepo, ListedTool } from '../api/images';
import type { AdminTemplate } from '../api/templates';
import { pollInterval } from '../components/images/images';
import { useAuthStore } from '../stores/auth';
import { mockRoutes, type Route } from '../test/fakes';
import ImageRepoView from './ImageRepoView.vue';

// Monaco needs a real browser; the stub shows what it would display.
vi.mock('../components/CodeView.vue', () => ({
  __esModule: true,
  default: defineComponent({
    props: {
      value: { type: String, required: true },
      original: { type: String, default: undefined },
    },
    setup: (p) => () => h('pre', { 'data-testid': 'code' }, `${p.original ?? ''}=>${p.value}`),
  }),
}));

const repoInfo: ImageRepo = {
  name: 'devboxes',
  provider: 'github',
  url: 'https://github.com/acme/devboxes',
  branch: 'main',
  registry: 'ghcr.io/acme',
  workflowPath: '.github/workflows/ide-images.yaml',
  pullCredentials: true,
  templates: [],
  access: { ok: true },
};

const build = (state: Build['state'], over: Partial<Build> = {}): Build => ({
  id: 7,
  number: 7,
  state,
  event: 'push',
  title: 'Update image python to 1.0.1',
  commit: 'abcdef1234567',
  url: 'https://github.com/acme/devboxes/actions/runs/7',
  ...over,
});

const images = (over: Partial<ImageList> = {}): ImageList => ({
  registry: 'ghcr.io/acme',
  defaultBaseImage: 'ghcr.io/alirionx/ide-workspaces-devbox-base:0.2.0',
  images: [
    {
      name: 'python',
      version: '1.0.0',
      description: 'Python',
      features: 1,
      reference: 'ghcr.io/acme/python',
      lastBuild: build('succeeded'),
    },
  ],
  ...over,
});

const toolList: ListedTool[] = [
  { name: 'clusterctl', aliases: [], programs: ['clusterctl'], description: 'Cluster API' },
  { name: 'oc', aliases: [], programs: ['oc'], description: 'OpenShift client' },
  { name: 'opentofu', aliases: [], programs: ['tofu'], description: 'Infrastructure as code' },
];

const python: Image = {
  name: 'python',
  image: 'ghcr.io/alirionx/ide-workspaces-devbox-base:0.2.0',
  features: [{ id: 'ghcr.io/devcontainers/features/python:1', options: { version: '3.13' } }],
  version: '1.0.0',
  description: 'Python',
  extensions: [],
  settings: {},
  tools: [],
  reference: 'ghcr.io/acme/python',
  path: 'images/python/devcontainer.json',
  sha: 'blob1',
  content: '{"name": "python"}',
};

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

function bodyOf(fetch: ReturnType<typeof mockRoutes>, method: string, url: string): unknown[] {
  return fetch.mock.calls
    .filter(([u, init]) => u === url && init?.method === method)
    .map(([, init]) => JSON.parse(init?.body as string));
}

async function type(id: string, value: string): Promise<void> {
  const input = q(id)?.querySelector('input');
  if (!input) throw new Error(`no input ${id}`);
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await nextTick();
}

function mountView(routes: Record<string, Route>, role: Role = 'image-maintainer') {
  const fetch = mockRoutes({
    'GET /api/image-repos/devboxes': [200, repoInfo],
    'GET /api/image-repos/devboxes/images': [200, images()],
    'GET /api/image-tools': [200, toolList],
    'GET /api/features': [200, { enabled: false, total: 0, hits: [] }],
    'GET /api/extensions': [200, { enabled: false, hits: [] }],
    ...routes,
  });
  const pinia = createPinia();
  setActivePinia(pinia);
  useAuthStore().setMe({
    username: 'mia',
    role,
    authType: 'local',
    mustChangePassword: false,
    csrfToken: 'x',
  });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/images', name: 'image-repos', component: { template: '<div />' } }],
  });
  const wrapper = mount(ImageRepoView, {
    props: { repo: 'devboxes' },
    attachTo: document.body,
    global: { plugins: [pinia, createVuetify(), router] },
  });
  return { fetch, wrapper };
}

async function openActions(wrapper: ReturnType<typeof mountView>['wrapper'], image: string) {
  await wrapper.get(`[data-testid="actions-${image}"]`).trigger('click');
  await flushPromises();
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('ImageRepoView (FP11-F-04 to FP11-F-06)', () => {
  it('lists the images with their last build and names a missing permission', async () => {
    const { wrapper } = mountView({
      'GET /api/image-repos/devboxes': [
        200,
        {
          ...repoInfo,
          access: { ok: false, error: 'access denied', permission: 'Contents (read and write)' },
        },
      ],
    });
    await flushPromises();
    expect(wrapper.text()).toContain('ghcr.io/acme/python');
    expect(wrapper.get('[data-testid="build-python"]').text()).toContain('Succeeded');
    expect(wrapper.get('[data-testid="access-error"]').text()).toContain(
      'lacks the permission Contents (read and write)',
    );
  });

  it('creates an image with a preview before the commit', async () => {
    const created: Image = { ...python, name: 'go', reference: 'ghcr.io/acme/go', sha: 'blob2' };
    const { fetch, wrapper } = mountView({
      'POST /api/image-repos/devboxes/images': [200, { ...created, sha: undefined }],
    });
    await flushPromises();

    q('new-image')?.click();
    await flushPromises();
    expect((q('field-base-image')?.querySelector('input') as HTMLInputElement).value).toBe(
      'ghcr.io/alirionx/ide-workspaces-devbox-base:0.2.0',
    );
    await type('field-image-name', 'go');
    q('add-feature')?.click();
    await nextTick();
    await type('feature-id-0', 'ghcr.io/devcontainers/features/go:1');
    await type('feature-options-0', '{oops');
    expect((q('preview-image') as HTMLButtonElement).disabled).toBe(true);
    await type('feature-options-0', '{"version": "1.25"}');

    q('preview-image')?.click();
    await flushPromises();
    expect(q('image-preview')?.textContent).toContain('{"name": "python"}');
    const request = {
      name: 'go',
      image: 'ghcr.io/alirionx/ide-workspaces-devbox-base:0.2.0',
      features: [{ id: 'ghcr.io/devcontainers/features/go:1', options: { version: '1.25' } }],
      version: '1.0.0',
      description: '',
      extensions: [],
      settings: {},
      tools: [],
    };
    expect(bodyOf(fetch, 'POST', '/api/image-repos/devboxes/images')).toEqual([
      { ...request, dryRun: true },
    ]);

    q('commit-image')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/image-repos/devboxes/images')[1]).toEqual({
      ...request,
      dryRun: false,
    });
    expect(wrapper.find('[data-testid="image-go"]').exists()).toBe(true);
  });

  it('leads through the steps and names what is missing (FP11-F-04)', async () => {
    const post = 'POST /api/image-repos/devboxes/images';
    const { fetch } = mountView({ [post]: [422, { error: 'the image go exists already' }] });
    await flushPromises();
    q('new-image')?.click();
    await flushPromises();
    const next = () => q('next') as HTMLButtonElement;
    const click = async (id: string) => {
      q(id)?.click();
      await flushPromises();
    };
    const shown = (id: string) => {
      let el = q(id);
      while (el && el.style.display !== 'none') el = el.parentElement;
      return el === null && q(id) !== null;
    };

    // Without a name the first step does not end; the others can be opened.
    expect(q('step-problem')?.textContent).toContain('Enter a name.');
    expect(next().disabled).toBe(true);
    expect(q('back')).toBeNull();
    await click('step-4');
    expect(shown('extensions')).toBe(true);
    expect(shown('field-image-name')).toBe(false);
    expect(q('step-problem')?.textContent).toContain('Basics: Enter a name.');
    expect(q('step-1')?.classList).toContain('v-stepper-item--error');
    await click('step-1');
    await type('field-image-name', 'go');

    await click('next');
    expect(shown('features')).toBe(true);
    await click('add-feature');
    await type('feature-id-0', 'ghcr.io/devcontainers/features/go:1');
    expect(q('step-2')?.textContent).toContain('Features (1)');
    await click('next');
    expect(shown('tools')).toBe(true);
    await click('next');
    expect(fetch.mock.calls.filter(([, init]) => init?.method === 'POST')).toEqual([]);

    // The last step asks the server; a refusal is shown there, and Back keeps the input.
    await click('next');
    expect(q('error')?.textContent).toContain('the image go exists already');
    expect((q('commit-image') as HTMLButtonElement).disabled).toBe(true);
    await click('back');
    expect(q('error')).toBeNull();
    expect(shown('extensions')).toBe(true);
    expect((q('field-image-name')?.querySelector('input') as HTMLInputElement).value).toBe('go');
  });

  it('imports, checks and saves extensions and settings (FP16-F-02 to FP16-F-04)', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const images = 'POST /api/image-repos/devboxes/images';
    const yaml = { state: 'found', name: 'YAML', publisher: 'Red Hat', verified: true };
    const { fetch } = mountView({
      [images]: [
        201,
        {
          ...python,
          name: 'yaml',
          uncheckedExtensions: ['some.ext'],
          bootstrap: [{ path: '.github/workflows/ide-images.yaml', action: 'updated' }],
        },
      ],
      'GET /api/extensions/redhat.vscode-yaml': [200, yaml],
      'GET /api/extensions/redhat.vscode-yaml?version=2.0.0': [200, { ...yaml, verified: false }],
      'GET /api/extensions/ms-python.vscode-pylance': [200, { state: 'missing' }],
      'GET /api/extensions/some.ext': [
        200,
        { state: 'unchecked', reason: 'open-vsx.org does not answer' },
      ],
    });
    const type = async (el: HTMLInputElement | HTMLTextAreaElement | null, v: string) => {
      if (!el) throw new Error('no field');
      el.value = v;
      el.dispatchEvent(new Event('input'));
      await vi.advanceTimersByTimeAsync(600);
      await flushPromises();
    };
    const disabled = () => (q('preview-image') as HTMLButtonElement).disabled;
    await flushPromises();
    q('new-image')?.click();
    await flushPromises();
    q('import-devcontainer')?.click();
    await nextTick();
    await type(
      q('import-text')?.querySelector('textarea') ?? null,
      `{"name": "yaml", "customizations": {"vscode": {
        "extensions": ["redhat.vscode-yaml", "ms-python.vscode-pylance", "some.ext", "-a.b"],
        "settings": {"editor.tabSize": 2}}}}`,
    );
    q('run-import')?.click();
    await vi.advanceTimersByTimeAsync(600);
    await flushPromises();

    expect(q('import-result')?.textContent).toContain(
      '0 Feature(s), 3 extension(s), 1 setting(s) and the name',
    );
    expect(q('import-skipped')?.textContent).toContain('-a.b');
    expect(q('extension-0')?.textContent).toContain('YAML by Red Hat');
    expect(q('extension-1')?.textContent).toContain('Open VSX does not have it');
    expect(q('extension-2')?.textContent).toContain('open-vsx.org does not answer');
    expect(disabled()).toBe(true);
    q('remove-extension-1')?.click();
    await type(q('extension-0')?.querySelector('input') ?? null, 'redhat.vscode-yaml@2.0.0');
    expect(q('extension-0')?.textContent).toContain('publisher not verified');
    expect(disabled()).toBe(false);

    const settings = () => q('field-settings')?.querySelector('textarea') ?? null;
    expect(settings()?.value).toBe('{\n  "editor.tabSize": 2\n}');
    await type(settings(), '[1]');
    expect(disabled()).toBe(true);
    await type(settings(), '{ "editor.tabSize": 4, /* wide */ }');
    q('preview-image')?.click();
    await flushPromises();
    expect(q('unchecked-extensions')?.textContent).toContain('some.ext');
    q('commit-image')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/image-repos/devboxes/images')[1]).toMatchObject({
      extensions: ['redhat.vscode-yaml@2.0.0', 'some.ext'],
      settings: { 'editor.tabSize': 4 },
      dryRun: false,
    });
    expect(document.body.textContent).toContain('updated first: .github/workflows/ide-images.yaml');
  });

  it('adds command-line tools from the list and own sources (FP19-F-04, FP19-F-05)', async () => {
    const path = '/api/image-repos/devboxes/images/python';
    const { fetch, wrapper } = mountView({
      [`GET ${path}`]: [200, { ...python, tools: [{ name: 'gone' }, { name: 'oc' }] }],
      [`PUT ${path}`]: [200, python],
    });
    await flushPromises();
    const disabled = () => (q('preview-image') as HTMLButtonElement).disabled;
    await openActions(wrapper, 'python');
    q('edit-image')?.click();
    await flushPromises();

    // An entry the list no longer has is marked and can be removed.
    expect(q('tool-0')?.textContent).toContain('Not in the list any more');
    expect(disabled()).toBe(true);
    q('remove-tool-0')?.click();
    await nextTick();
    expect(disabled()).toBe(false);
    await type('tool-version-0', '{{ exec }}');
    expect(disabled()).toBe(true);
    await type('tool-version-0', '4.20');

    const search = q('tool-search')?.querySelector('input');
    search?.focus();
    search?.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
    await type('tool-search', 'tofu');
    await flushPromises();
    expect(q('tool-hit-oc')).toBeNull();
    expect(q('tool-hit-opentofu')?.textContent).toContain('Programs: tofu.');
    q('tool-hit-opentofu')?.click();
    await flushPromises();

    q('add-own-tool')?.click();
    await flushPromises();
    q('add-github-tool')?.click();
    await flushPromises();
    expect(q('own-source-note')?.textContent).toContain('only sources you trust');
    await type('tool-name-2', 'tkn');
    expect(disabled()).toBe(true);
    await type('tool-github-2', 'tektoncd/cli');
    expect(disabled()).toBe(false);

    q('preview-image')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PUT', path)[0]).toMatchObject({
      tools: [
        { name: 'oc', version: '4.20' },
        { name: 'opentofu' },
        { name: 'tkn', github: 'tektoncd/cli' },
      ],
    });
  });

  it('imports a devcontainer.json into a new image (FP12-F-09)', async () => {
    const { fetch } = mountView({
      'POST /api/image-repos/devboxes/images': [200, { ...python, name: 'my-app', sha: undefined }],
    });
    await flushPromises();
    q('new-image')?.click();
    await flushPromises();
    q('import-devcontainer')?.click();
    await nextTick();
    const text = q('import-text')?.querySelector('textarea');
    if (!text) throw new Error('no textarea');
    text.value = `{
      // comment
      "name": "My App",
      "image": "mcr.microsoft.com/devcontainers/base:ubuntu",
      "features": { "ghcr.io/devcontainers/features/node:1": "22", "./local": {}, },
      "postCreateCommand": "npm ci",
    }`;
    text.dispatchEvent(new Event('input'));
    await nextTick();
    q('run-import')?.click();
    await nextTick();

    expect(q('import-panel')).toBeNull();
    expect(q('import-image')?.textContent).toContain('mcr.microsoft.com/devcontainers/base:ubuntu');
    expect(q('import-skipped')?.textContent).toContain('./local');
    expect(q('import-skipped')?.textContent).toContain('postCreateCommand');
    expect((q('field-image-name')?.querySelector('input') as HTMLInputElement).value).toBe(
      'my-app',
    );
    expect((q('feature-id-0')?.querySelector('input') as HTMLInputElement).value).toBe(
      'ghcr.io/devcontainers/features/node:1',
    );
    // Nothing is sent before the preview, and the base image stays the default.
    expect(bodyOf(fetch, 'POST', '/api/image-repos/devboxes/images')).toEqual([]);
    q('preview-image')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'POST', '/api/image-repos/devboxes/images')[0]).toMatchObject({
      name: 'my-app',
      image: 'ghcr.io/alirionx/ide-workspaces-devbox-base:0.2.0',
      features: [{ id: 'ghcr.io/devcontainers/features/node:1', options: { version: '22' } }],
      dryRun: true,
    });
  });

  it('shows why a pasted text cannot be imported (FP12-F-09)', async () => {
    mountView({});
    await flushPromises();
    q('new-image')?.click();
    await flushPromises();
    q('import-devcontainer')?.click();
    await nextTick();
    const text = q('import-text')?.querySelector('textarea') as HTMLTextAreaElement;
    text.value = '{"name": ';
    text.dispatchEvent(new Event('input'));
    await nextTick();
    q('run-import')?.click();
    await nextTick();
    expect(q('import-panel')?.textContent).toContain('no valid devcontainer.json');
    expect(q('import-result')).toBeNull();
  });

  it('changes an image only with a higher version and shows the diff', async () => {
    const { fetch, wrapper } = mountView({
      'GET /api/image-repos/devboxes/images/python': [200, python],
      'PUT /api/image-repos/devboxes/images/python': [
        200,
        { ...python, version: '1.0.1', content: 'new', previous: 'old' },
      ],
    });
    await flushPromises();
    await openActions(wrapper, 'python');
    q('edit-image')?.click();
    await flushPromises();

    expect((q('field-version')?.querySelector('input') as HTMLInputElement).value).toBe('1.0.1');
    await type('field-version', '1.0.0');
    expect((q('preview-image') as HTMLButtonElement).disabled).toBe(true);
    await type('field-version', '1.0.1');
    q('preview-image')?.click();
    await flushPromises();
    expect(q('image-preview')?.textContent).toBe('old=>new');
    expect(bodyOf(fetch, 'PUT', '/api/image-repos/devboxes/images/python')[0]).toMatchObject({
      version: '1.0.1',
      sha: 'blob1',
      features: python.features,
      dryRun: true,
    });
  });

  it('refreshes the last build while it runs', async () => {
    vi.useFakeTimers();
    const { wrapper } = mountView({
      'GET /api/image-repos/devboxes/images': [
        200,
        images({
          images: [{ ...images().images[0]!, lastBuild: build('running') }],
        }),
      ],
      'GET /api/image-repos/devboxes/images/python/builds': [
        200,
        { running: false, builds: [build('failed')] },
      ],
    });
    await flushPromises();
    expect(wrapper.get('[data-testid="build-python"]').text()).toContain('Running');
    await vi.advanceTimersByTimeAsync(pollInterval);
    await flushPromises();
    expect(wrapper.get('[data-testid="build-python"]').text()).toContain('Failed');
  });

  it('starts a rebuild from the builds dialog', async () => {
    const { fetch, wrapper } = mountView({
      'GET /api/image-repos/devboxes/images/python/builds': [
        200,
        { running: false, builds: [build('failed')] },
      ],
      'POST /api/image-repos/devboxes/images/python/builds': [202, { runID: 8 }],
    });
    await flushPromises();
    await wrapper.get('[data-testid="build-python"]').trigger('click');
    await flushPromises();
    expect(q('builds')?.textContent).toContain('abcdef1');
    q('rebuild')?.click();
    await flushPromises();
    expect(fetch).toHaveBeenCalledWith(
      '/api/image-repos/devboxes/images/python/builds',
      expect.objectContaining({ method: 'POST' }),
    );
    expect(q('rebuild-started')).not.toBeNull();
  });

  it('offers "Use in template" to admins only', async () => {
    const { wrapper } = mountView({});
    await flushPromises();
    await openActions(wrapper, 'python');
    expect(q('use-image')).toBeNull();
  });

  it('pins a built version by digest in a template after a diff', async () => {
    const digest = 'sha256:' + 'a'.repeat(64);
    const tmpl = (name: string, over: Partial<AdminTemplate> = {}): AdminTemplate => ({
      name,
      displayName: name,
      image: 'ghcr.io/acme/python:0.9.0',
      defaults: { cpu: '1', memory: '2Gi', storage: '10Gi' },
      limits: { cpu: '4', memory: '8Gi', storage: '50Gi' },
      deprecated: false,
      env: [],
      managedByHelm: false,
      workspaces: 1,
      createdAt: '2026-12-08T10:00:00Z',
      ...over,
    });
    const { fetch, wrapper } = mountView(
      {
        'GET /api/admin/templates': [
          200,
          [tmpl('python-dev'), tmpl('base', { managedByHelm: true })],
        ],
        'GET /api/image-repos/devboxes/images/python/digest?version=1.0.0': [
          200,
          {
            version: '1.0.0',
            digest,
            image: `ghcr.io/acme/python:1.0.0@${digest}`,
            imageRepository: 'devboxes',
          },
        ],
        'PATCH /api/admin/templates/python-dev': [200, tmpl('python-dev')],
      },
      'admin',
    );
    await flushPromises();
    await openActions(wrapper, 'python');
    q('use-image')?.click();
    await flushPromises();
    expect(q('digest')?.textContent).toContain(`python:1.0.0@${digest}`);

    // The template select offers only templates created in the UI.
    q('field-template')
      ?.querySelector<HTMLElement>('.v-field')
      ?.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
    await flushPromises();
    const options = [...document.body.querySelectorAll<HTMLElement>('.v-list-item')].filter((el) =>
      ['python-dev', 'base'].includes(el.textContent?.trim() ?? ''),
    );
    expect(options.map((el) => el.textContent?.trim())).toEqual(['python-dev']);
    options[0]?.click();
    await flushPromises();
    expect(q('code')?.textContent).toContain(
      `image: ghcr.io/acme/python:0.9.0\nimageRepository: \n=>image: ghcr.io/acme/python:1.0.0@${digest}\nimageRepository: devboxes`,
    );
    expect(q('use-dialog')?.textContent).toContain('running workspaces of the template restart');

    q('use-in-template')?.click();
    await flushPromises();
    expect(bodyOf(fetch, 'PATCH', '/api/admin/templates/python-dev')).toEqual([
      { image: `ghcr.io/acme/python:1.0.0@${digest}`, imageRepository: 'devboxes' },
    ]);
  });
});
