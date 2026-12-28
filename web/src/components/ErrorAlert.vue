<script setup lang="ts">
import { computed, ref } from 'vue';
import { ApiError, errorMessage } from '../api/client';

// An error for people, with the original Kubernetes error expandable (NF-10).
const props = defineProps<{ error: unknown }>();

const showDetails = ref(false);
const message = computed(() => (props.error ? errorMessage(props.error) : ''));
const details = computed(() => (props.error instanceof ApiError ? props.error.details : ''));
</script>

<template>
  <v-alert v-if="error" type="error" variant="tonal" density="compact" data-testid="error">
    <div>{{ message }}</div>
    <template v-if="details">
      <v-btn
        variant="text"
        size="small"
        class="px-0 mt-1"
        :aria-expanded="showDetails"
        @click="showDetails = !showDetails"
      >
        {{ showDetails ? 'Hide details' : 'Show details' }}
      </v-btn>
      <pre v-if="showDetails" class="text-body-small mt-1 details">{{ details }}</pre>
    </template>
  </v-alert>
</template>

<style scoped>
.details {
  white-space: pre-wrap;
  word-break: break-word;
}
</style>
