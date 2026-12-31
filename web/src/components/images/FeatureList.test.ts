import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { reactive } from 'vue';
import { createVuetify } from 'vuetify';
import type { FeatureHit, FeatureInfo } from '../../api/images';
import { mockRoutes, type Route } from '../../test/fakes';
import FeatureList from './FeatureList.vue';
import type { FeatureRow } from './images';

const node: FeatureHit = {
  id: 'ghcr.io/devcontainers/features/node',
  reference: 'ghcr.io/devcontainers/features/node:2',
  major: '2',
  name: 'Node.js',
  description: '<b>Installs</b> Node.js',
  publisher: 'Dev Container Spec Maintainers',
  documentationURL: 'https://github.com/devcontainers/features/tree/main/src/node',
  official: true,
};
const nodeInfo: FeatureInfo = {
  ...node,
  options: [
    { name: 'version', type: 'string', default: 'lts', values: ['lts', '22'] },
    { name: 'installYarn', type: 'boolean', default: false },
  ],
};
const old: FeatureHit = {
  id: 'ghcr.io/jane/features/old',
  reference: 'ghcr.io/jane/features/old:0',
  major: '0',
  name: 'Old',
  deprecated: true,
  noEffect: ['privileged mode', 'mounts'],
};
const on: Record<string, Route> = {
  'GET /api/features': [200, { enabled: true, total: 0, hits: [] }],
};
const info = (id: string) => `GET /api/features/info?${new URLSearchParams({ id }).toString()}`;

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

async function type(id: string, value: string): Promise<void> {
  const input = q(id)!.querySelector('input')!;
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await vi.advanceTimersByTimeAsync(500);
  await flushPromises();
}

async function mountList(routes: Record<string, Route>, initial: FeatureRow[] = []) {
  const rows = reactive(initial); // like the ref of the image dialog
  vi.useFakeTimers();
  const fetch = mockRoutes(routes);
  mount(FeatureList, {
    props: {
      modelValue: rows,
    },
    attachTo: document.body,
    global: { plugins: [createVuetify()] },
  });
  await flushPromises();
  return { fetch, rows: () => rows };
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('FeatureList (FP-18)', () => {
  it('finds a Feature, adds it once and fills in an option (FP18-F-01 to FP18-F-06)', async () => {
    const { fetch, rows } = await mountList({
      ...on,
      'GET /api/features?q=node': [200, { enabled: true, total: 45, hits: [node, old] }],
      [info(node.id)]: [200, nodeInfo],
      [info(old.id)]: [200, { ...old, options: [] }],
    });
    expect(q('features')?.textContent).toContain('root during the image build');
    expect(q('features')?.textContent).toContain('third-party code');

    q('search-features')?.click();
    await flushPromises();
    await type('feature-query', ' node ');
    expect(q('feature-total')?.textContent).toContain('The first 2 of 45 Features');
    const hit = q(`feature-hit-${node.id}`)!;
    expect(hit.textContent).toContain('Official');
    expect(hit.textContent).toContain('By Dev Container Spec Maintainers');
    expect(hit.textContent).toContain('<b>Installs</b>');
    const link = hit.querySelector('a')!;
    expect(link.getAttribute('href')).toBe(node.documentationURL);
    expect(link.rel).toBe('noopener noreferrer');
    expect(link.target).toBe('_blank');
    const oldHit = q(`feature-hit-${old.id}`)!;
    expect(oldHit.textContent).toContain('Deprecated');
    expect(oldHit.textContent).toContain('No effect in workspaces: privileged mode, mounts.');
    expect(oldHit.querySelector('a')).toBeNull();

    q(`add-hit-${node.id}`)?.click();
    await vi.advanceTimersByTimeAsync(500);
    await flushPromises();
    expect(rows()).toEqual([{ id: node.reference, options: '' }]);
    expect((q(`add-hit-${node.id}`) as HTMLButtonElement).disabled).toBe(true);

    // The options of an added Feature are open; a click takes one over.
    expect(q('option-0-version')?.textContent).toContain('E.g.: lts, 22. Default: lts.');
    q('option-0-version')?.click();
    q('option-0-installYarn')?.click();
    await flushPromises();
    expect(rows()[0]?.options).toBe('{"version":"lts","installYarn":false}');
    expect(q('option-0-version')?.classList).toContain('v-list-item--disabled');

    // Invalid JSON is not changed.
    await type('feature-options-0', '{"version": ');
    q('option-0-installYarn')?.click();
    await flushPromises();
    expect(rows()[0]?.options).toBe('{"version": ');

    q(`add-hit-${old.id}`)?.click();
    await vi.advanceTimersByTimeAsync(500);
    await flushPromises();
    expect(q('feature-info-1')?.textContent).toContain('without options');
    expect(q('feature-info-1')?.textContent).toContain('privileged mode');
    expect(fetch.mock.calls.filter(([u]) => u.includes(encodeURIComponent(node.id)))).toHaveLength(
      1,
    );
  });

  it('knows the options of existing Features, also of another version (FP18-F-06, FP18-F-07)', async () => {
    await mountList({ ...on, [info(node.id)]: [200, nodeInfo] }, [
      { id: 'ghcr.io/devcontainers/features/node:1', options: '{"version":"20"}' },
      { id: 'registry.example.org/acme/own:1', options: '' },
    ]);
    expect(q('toggle-options-0')?.textContent).toContain('Options (2)');
    expect(q('other-major-0')?.textContent).toContain(
      'The catalog has version 2; the options of version 1 may differ.',
    );
    expect(q('option-0-version')).toBeNull();
    q('toggle-options-0')?.click();
    await flushPromises();
    expect(q('option-0-version')).not.toBeNull();
    // A Feature outside the catalog has no options and stays.
    expect(q('feature-1')).not.toBeNull();
    expect(q('feature-info-1')).toBeNull();
  });

  it('marks a Feature of the list in any version and fills an empty row (FP18-F-03)', async () => {
    const { rows } = await mountList(
      {
        ...on,
        'GET /api/features?q=n': [200, { enabled: true, total: 2, hits: [node, old] }],
      },
      [
        { id: 'ghcr.io/devcontainers/features/node:1.6', options: '' },
        { id: '', options: '' },
      ],
    );
    q('search-features')?.click();
    await flushPromises();
    await type('feature-query', 'n');
    expect(q(`add-hit-${node.id}`)?.textContent).toContain('Added');
    q(`add-hit-${old.id}`)?.click();
    await flushPromises();
    expect(rows().map((r) => r.id)).toEqual([
      'ghcr.io/devcontainers/features/node:1.6',
      old.reference,
    ]);
  });

  it('names the reason when the catalog cannot be loaded (FP18-F-12)', async () => {
    const failed: Route = [502, { error: 'the catalog cannot be loaded: x does not answer' }];
    const { rows } = await mountList({
      ...on,
      'GET /api/features?q=node': failed,
      [info(node.id)]: failed,
    });
    q('search-features')?.click();
    await flushPromises();
    await type('feature-query', 'node');
    expect(q('error')?.textContent).toContain('x does not answer');
    q('add-feature')?.click();
    await flushPromises();
    await type('feature-id-0', node.reference);
    expect(rows()[0]?.id).toBe(node.reference);
    expect(q('feature-info-0')).toBeNull();
  });

  it('has no search when it is switched off (FP18-F-09)', async () => {
    const { fetch } = await mountList(
      { 'GET /api/features': [200, { enabled: false, total: 0, hits: [] }] },
      [{ id: node.reference, options: '' }],
    );
    expect(q('search-features')).toBeNull();
    expect(q('add-feature')).not.toBeNull();
    expect(fetch).toHaveBeenCalledTimes(1);
  });
});
