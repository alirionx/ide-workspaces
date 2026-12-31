import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { reactive } from 'vue';
import { createVuetify } from 'vuetify';
import type { ExtensionHit } from '../../api/images';
import { mockRoutes, type Route } from '../../test/fakes';
import ExtensionList from './ExtensionList.vue';

const yaml: ExtensionHit = {
  id: 'redhat.vscode-yaml',
  name: 'YAML',
  description: '<b>YAML</b> support',
  downloads: 9754374,
  verified: true,
};
const sort: ExtensionHit = { id: 'Jane.yaml-sort', name: 'YAML Sort', downloads: 12 };
const on: Record<string, Route> = {
  'GET /api/extensions': [200, { enabled: true, hits: [] }],
  'GET /api/extensions?q=yaml': [200, { enabled: true, hits: [yaml, sort] }],
  'GET /api/extensions/redhat.vscode-yaml': [
    200,
    { state: 'found', name: 'YAML', publisher: 'Red Hat', verified: true },
  ],
};

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

async function searchFor(text: string): Promise<void> {
  const input = q('extension-search')!.querySelector('input')!;
  input.focus();
  input.value = text;
  input.dispatchEvent(new Event('input'));
  await vi.advanceTimersByTimeAsync(600);
  await flushPromises();
}

async function mountList(routes: Record<string, Route>, initial: string[] = []) {
  const rows = reactive(initial); // like the ref of the image dialog
  vi.useFakeTimers();
  const fetch = mockRoutes(routes);
  mount(ExtensionList, {
    props: { modelValue: rows },
    attachTo: document.body,
    global: { plugins: [createVuetify()] },
  });
  await flushPromises();
  return { fetch, rows };
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('ExtensionList (FP16-F-12)', () => {
  it('finds an extension, fills the empty row and checks it', async () => {
    const { rows } = await mountList(on, ['']);
    await searchFor('yaml');
    const hit = q('extension-hit-redhat.vscode-yaml');
    expect(hit?.textContent).toContain('redhat.vscode-yaml · 9.8M downloads');
    expect(hit?.textContent).toContain('<b>YAML</b> support');
    expect(q('extension-hit-Jane.yaml-sort')?.textContent).toContain('publisher not verified');
    hit?.click();
    await vi.advanceTimersByTimeAsync(600);
    await flushPromises();
    expect([...rows]).toEqual(['redhat.vscode-yaml']);
    expect(q('extension-0')?.textContent).toContain('YAML by Red Hat');
    expect(q('extension-search')?.querySelector('input')?.value).toBe('');
  });

  it('leaves out what is listed, in any version and case', async () => {
    await mountList({ ...on, 'GET /api/extensions/jane.yaml-sort?version=1.0.0': [200, {}] }, [
      'jane.yaml-sort@1.0.0',
    ]);
    await searchFor('yaml');
    expect(q('extension-hit-redhat.vscode-yaml')).not.toBeNull();
    expect(q('extension-hit-Jane.yaml-sort')).toBeNull();
  });

  it('names the reason when Open VSX does not answer; typing in still works', async () => {
    const { rows } = await mountList({
      ...on,
      'GET /api/extensions?q=yaml': [
        502,
        { error: 'extensions cannot be searched: open-vsx.org does not answer' },
      ],
    });
    await searchFor('yaml');
    expect(q('extension-search')?.textContent).toContain('open-vsx.org does not answer. You can');
    q('add-extension')?.click();
    await flushPromises();
    expect(rows).toHaveLength(1);
    expect(q('extension-0')).not.toBeNull();
  });

  it('has no search when Open VSX is switched off (FP16-F-05)', async () => {
    const { fetch } = await mountList({
      'GET /api/extensions': [200, { enabled: false, hits: [] }],
    });
    expect(q('extension-search')).toBeNull();
    expect(q('add-extension')).not.toBeNull();
    expect(fetch).toHaveBeenCalledTimes(1);
  });
});
