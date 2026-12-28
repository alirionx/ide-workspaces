<script setup lang="ts">
import { mdiAlertCircle, mdiCheckCircle, mdiHelpCircle } from '@mdi/js';
import { computed, onMounted } from 'vue';
import { useHealthStore } from '../stores/health';

// Backend status and version at the bottom of the navigation (FP0-F-03).
const health = useHealthStore();

const status = computed(() => {
  switch (health.state) {
    case 'ok':
      return { text: 'OK', color: 'success', icon: mdiCheckCircle };
    case 'error':
      return { text: 'unreachable', color: 'error', icon: mdiAlertCircle };
    default:
      return { text: 'checking…', color: 'grey', icon: mdiHelpCircle };
  }
});

onMounted(() => health.check());
</script>

<template>
  <div class="d-flex align-center ga-2 text-body-small pa-3" data-testid="backend-status">
    <v-icon :icon="status.icon" :color="status.color" size="small" />
    <span class="text-no-wrap" :title="health.error || undefined">Backend: {{ status.text }}</span>
    <v-chip v-if="health.version" size="x-small" class="version" :title="health.version">
      <span class="text-truncate">{{ health.version }}</span>
    </v-chip>
  </div>
</template>

<style scoped>
.version {
  min-width: 0;
}
.version :deep(.v-chip__content) {
  min-width: 0;
}
</style>
