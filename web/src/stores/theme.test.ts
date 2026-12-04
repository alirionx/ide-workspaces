import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it } from 'vitest';
import { initialTheme, useThemeStore } from './theme';

describe('theme store (NF-11)', () => {
  beforeEach(() => {
    localStorage.clear();
    setActivePinia(createPinia());
  });

  it('uses the stored choice', () => {
    localStorage.setItem('iac-workspaces.theme', 'dark');
    expect(initialTheme()).toBe('dark');
  });

  it('toggles and remembers the theme', () => {
    localStorage.setItem('iac-workspaces.theme', 'light');
    const theme = useThemeStore();
    expect(theme.toggle()).toBe('dark');
    expect(localStorage.getItem('iac-workspaces.theme')).toBe('dark');
    expect(theme.toggle()).toBe('light');
  });
});
