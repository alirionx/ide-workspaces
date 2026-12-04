import { defineStore } from 'pinia';
import { ref } from 'vue';
import { fetchHealth } from '../api/client';

export type HealthState = 'unknown' | 'ok' | 'error';

// Backend reachability for the start page (FP0-F-03).
export const useHealthStore = defineStore('health', () => {
  const state = ref<HealthState>('unknown');
  const version = ref('');
  const error = ref('');

  async function check(): Promise<void> {
    try {
      const health = await fetchHealth();
      state.value = health.status === 'ok' ? 'ok' : 'error';
      version.value = health.version;
      error.value = state.value === 'ok' ? '' : `Unexpected status "${health.status}"`;
    } catch (e) {
      state.value = 'error';
      error.value = e instanceof Error ? e.message : String(e);
    }
  }

  return { state, version, error, check };
});
