<script setup lang="ts">
import { computed } from 'vue';
import type { IdleTimeout } from '../../api/workspaces';
import { idleHint, idleOptions } from './idle';

// The time without use after which a workspace stops (FP7-F-13), within the template's maximum.
const minutes = defineModel<number>({ required: true });
const props = defineProps<{ template?: IdleTimeout }>();

const items = computed(() => idleOptions(minutes.value, props.template));
</script>

<template>
  <v-select
    v-model="minutes"
    :items="items"
    label="Stop when unused"
    :hint="idleHint(template)"
    persistent-hint
    data-testid="field-idle"
  />
</template>
