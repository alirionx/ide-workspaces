<script setup lang="ts">
import { computed } from 'vue';
import type { LimitsInfo } from '../../api/limits';
import { leftText, shortages, type Amounts } from './limits';

// What is left of the owner's limits, and the limit in the way of the chosen values, before the
// server is asked (FP9-F-13).
const props = defineProps<{
  info: LimitsInfo | null;
  need: Partial<Amounts>;
  // What the changed workspace uses itself and gives back.
  own?: Partial<Amounts>;
  // The owner, when an admin acts for another user.
  owner?: string;
}>();

const left = computed(() => (props.info ? leftText(props.info, props.own) : ''));
const problems = computed(() => (props.info ? shortages(props.info, props.need, props.own) : []));
</script>

<template>
  <div v-if="left" data-testid="limits-hint">
    <p class="text-body-medium text-medium-emphasis" data-testid="limits-left">
      Left within {{ owner ? `the limits of ${owner}` : 'your limits' }}: {{ left }}
    </p>
    <v-alert
      v-if="problems.length"
      type="warning"
      variant="tonal"
      density="compact"
      class="mt-2"
      data-testid="limits-short"
    >
      <div v-for="p in problems" :key="p">{{ p }}</div>
    </v-alert>
  </div>
</template>
