<script setup lang="ts">
import { mdiCheckCircle, mdiAlertCircle, mdiHelpCircle } from '@mdi/js';
import { computed, onMounted } from 'vue';
import { useHealthStore } from '../stores/health';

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
  <v-card max-width="480" variant="outlined">
    <v-card-title>Welcome to ide-workspaces</v-card-title>
    <v-card-text>
      <div class="d-flex align-center ga-2" data-testid="backend-status">
        <v-icon :icon="status.icon" :color="status.color" />
        <span>Backend: {{ status.text }}</span>
        <v-chip v-if="health.version" size="small" label>{{ health.version }}</v-chip>
      </div>
      <v-alert v-if="health.error" type="error" variant="tonal" density="compact" class="mt-3">
        {{ health.error }}
      </v-alert>
    </v-card-text>
  </v-card>
</template>
