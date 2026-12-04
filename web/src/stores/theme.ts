import { defineStore } from 'pinia';
import { ref } from 'vue';

export type ThemeName = 'light' | 'dark';

const storageKey = 'ide-workspaces.theme';

// The stored choice wins; without one the operating system's preference decides (NF-11).
export function initialTheme(): ThemeName {
  const stored = globalThis.localStorage?.getItem(storageKey);
  if (stored === 'light' || stored === 'dark') return stored;
  return globalThis.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

export const useThemeStore = defineStore('theme', () => {
  const name = ref<ThemeName>(initialTheme());

  function toggle(): ThemeName {
    name.value = name.value === 'dark' ? 'light' : 'dark';
    globalThis.localStorage?.setItem(storageKey, name.value);
    return name.value;
  }

  return { name, toggle };
});
