import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { nextTick } from 'vue';
import { createVuetify } from 'vuetify';
import type { GitCredentials } from '../../api/gitCredentials';
import { mockRoutes } from '../../test/fakes';
import GitCredentialsCard from './GitCredentialsCard.vue';

const q = (id: string) => document.body.querySelector<HTMLElement>(`[data-testid="${id}"]`);

async function type(id: string, value: string): Promise<void> {
  const input = q(id)?.querySelector('input');
  if (!input) throw new Error(`no input ${id}`);
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await nextTick();
}

const github: GitCredentials = {
  enabled: true,
  credentials: [{ host: 'github.com', username: 'alice', updatedAt: '2026-12-23T09:00:00Z' }],
};

function mountCard() {
  return mount(GitCredentialsCard, {
    props: { username: 'alice' },
    attachTo: document.body,
    global: { plugins: [createVuetify()] },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('GitCredentialsCard (FP13-F-01)', () => {
  it('adds the token of a host through PUT, with the host lowercased', async () => {
    const fetch = mockRoutes({
      'GET /api/me/git-credentials': [200, { enabled: true, credentials: [] }],
      'PUT /api/me/git-credentials/git.example.com%3A3000': [
        200,
        {
          enabled: true,
          credentials: [
            { host: 'git.example.com:3000', username: 'al', updatedAt: '2026-12-23T09:00:00Z' },
          ],
        },
      ],
    });
    mountCard();
    await flushPromises();
    expect(q('git-credentials-none')).not.toBeNull();

    q('add-git-credential')?.click();
    await flushPromises();
    expect(q('field-git-username')?.querySelector('input')?.value).toBe('alice');
    expect(q('save-git-credential')?.classList).toContain('v-btn--disabled');

    await type('field-git-host', 'https://github.com');
    await type('field-git-token', 'secret');
    expect(q('save-git-credential')?.classList).toContain('v-btn--disabled');
    await type('field-git-host', ' Git.Example.com:3000 ');
    await type('field-git-username', ' al ');
    await type('field-git-token', 'two words');
    expect(q('save-git-credential')?.classList).toContain('v-btn--disabled');
    await type('field-git-token', 'tok_123');
    q('save-git-credential')?.click();
    await flushPromises();

    const call = fetch.mock.calls.find(([, init]) => init?.method === 'PUT');
    expect(call?.[0]).toBe('/api/me/git-credentials/git.example.com%3A3000');
    expect(JSON.parse(call?.[1]?.body as string)).toEqual({ username: 'al', token: 'tok_123' });
    expect(q('git-credential-git.example.com:3000')?.textContent).toContain('al');
  });

  it('replaces a token with the host fixed and deletes an entry', async () => {
    const fetch = mockRoutes({
      'GET /api/me/git-credentials': [200, github],
      'PUT /api/me/git-credentials/github.com': [200, github],
      'DELETE /api/me/git-credentials/github.com': [204],
    });
    mountCard();
    await flushPromises();
    expect(q('git-credential-github.com')?.textContent).toContain('alice');

    q('replace-github.com')?.click();
    await flushPromises();
    const host = q('field-git-host')?.querySelector('input');
    expect(host?.value).toBe('github.com');
    expect(host?.disabled).toBe(true);
    expect(q('field-git-token')?.querySelector('input')?.value).toBe('');
    await type('field-git-token', 'new_token');
    q('save-git-credential')?.click();
    await flushPromises();
    const put = fetch.mock.calls.find(([, init]) => init?.method === 'PUT');
    expect(JSON.parse(put?.[1]?.body as string)).toEqual({ username: 'alice', token: 'new_token' });

    q('delete-github.com')?.click();
    await flushPromises();
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'DELETE')).toBe(true);
  });

  it('shows when the installation turned Git credentials off', async () => {
    mockRoutes({ 'GET /api/me/git-credentials': [200, { enabled: false, credentials: [] }] });
    mountCard();
    await flushPromises();
    expect(q('git-credentials-off')).not.toBeNull();
    expect(q('add-git-credential')).toBeNull();
  });
});
