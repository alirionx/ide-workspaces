<script setup lang="ts">
import { computed } from 'vue';
import type { LimitsInfo } from '../../api/limits';
import { useRows } from './limits';

// What the user has in use of each limit (FP9-F-12); nothing without limits.
const props = defineProps<{ info: LimitsInfo | null }>();

const rows = computed(() => (props.info ? useRows(props.info) : []));

function color(percent: number): string {
  return percent >= 100 ? 'error' : percent >= 80 ? 'warning' : 'primary';
}
</script>

<template>
  <v-card v-if="rows.length" class="mb-6" data-testid="limits-use">
    <v-card-text class="d-flex flex-wrap ga-6">
      <div v-for="row in rows" :key="row.kind" class="use" :data-testid="`use-${row.kind}`">
        <div class="d-flex justify-space-between text-body-medium mb-1">
          <span class="text-medium-emphasis">{{ row.title }}</span>
          <span>{{ row.used }} of {{ row.limit }}</span>
        </div>
        <v-progress-linear
          :model-value="Math.min(100, row.percent)"
          :color="color(row.percent)"
          :aria-label="`${row.title}: ${row.used} of ${row.limit}`"
          rounded
          height="6"
        />
        <div v-if="row.retained" class="text-body-small text-medium-emphasis mt-1">
          {{ row.retained }} of it in retained volumes
        </div>
        <div
          v-else-if="row.kind === 'cpu' || row.kind === 'memory'"
          class="text-body-small text-medium-emphasis mt-1"
        >
          Running workspaces only
        </div>
      </div>
    </v-card-text>
  </v-card>
</template>

<style scoped>
.use {
  flex: 1 1 180px;
}
</style>
