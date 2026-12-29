import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createVuetify } from 'vuetify';
import { workspace } from '../../test/fakes';
import OpenPortDialog from './OpenPortDialog.vue';
import WorkspaceMenu from './WorkspaceMenu.vue';
import { parsePort, portRule, portUrl } from './ports';

const q = <T extends HTMLElement = HTMLElement>(id: string) =>
  document.body.querySelector<T>(`[data-testid="${id}"]`);

async function openDialog() {
  const wrapper = mount(OpenPortDialog, {
    attachTo: document.body,
    props: { modelValue: false, workspace: workspace('box') },
    global: { plugins: [createVuetify()] },
  });
  await wrapper.setProps({ modelValue: true });
  await flushPromises();
  return wrapper;
}

async function type(value: string): Promise<void> {
  const input = q('port')!.querySelector('input')!;
  input.value = value;
  input.dispatchEvent(new Event('input'));
  await flushPromises();
}

afterEach(() => {
  vi.unstubAllGlobals();
  document.body.innerHTML = '';
});

describe('ports (FP10-F-01)', () => {
  it.each([
    ['1', 1],
    [' 8000 ', 8000],
    ['65535', 65535],
    ['', null],
    ['0', null],
    ['08000', null],
    ['8080', null],
    ['65536', null],
    ['80a', null],
    ['-1', null],
    ['1.5', null],
  ])('parses %j', (text, want) => {
    expect(parsePort(text)).toBe(want);
    expect(portRule(text) === true).toBe(want !== null);
  });

  it('builds the address from the template of the API', () => {
    expect(portUrl({ portUrlTemplate: 'https://{port}-alice-box.ide.test' }, 5173)).toBe(
      'https://5173-alice-box.ide.test',
    );
  });
});

describe('OpenPortDialog (FP10-F-09)', () => {
  it('shows the address and opens it in a new tab', async () => {
    const openWindow = vi.fn();
    vi.stubGlobal('open', openWindow);
    const wrapper = await openDialog();
    expect(q('port-preview')).toBeNull();
    expect(q<HTMLButtonElement>('open-port')!.disabled).toBe(true);

    await type('8000');
    const url = portUrl(workspace('box'), 8000);
    expect(q('port-preview')!.textContent).toContain(url);
    q('open-port')!.click();
    await flushPromises();
    expect(openWindow).toHaveBeenCalledWith(url, '_blank', 'noopener');
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]]);
  });

  it('refuses the port of code-server', async () => {
    await openDialog();
    await type('8080');
    expect(q('port-preview')).toBeNull();
    expect(q<HTMLButtonElement>('open-port')!.disabled).toBe(true);
    expect(document.body.textContent).toContain('Port 8080 is VS Code itself');
  });
});

describe('WorkspaceMenu (FP10-F-09)', () => {
  it.each([
    ['Running', false, false],
    ['Stopped', false, true],
    ['Running', true, true],
  ] as const)('phase %s, deleting %s', async (phase, deleting, disabled) => {
    const wrapper = mount(WorkspaceMenu, {
      attachTo: document.body,
      props: { workspace: { ...workspace('box'), phase, deleting } },
      global: { plugins: [createVuetify()] },
    });
    await wrapper.get('[data-testid="more"]').trigger('click');
    await flushPromises();
    const item = q('menu-port')!;
    expect(item.classList.contains('v-list-item--disabled')).toBe(disabled);
    if (!disabled) {
      item.click();
      expect(wrapper.emitted('port')).toHaveLength(1);
    }
  });
});
