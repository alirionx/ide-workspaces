<script setup lang="ts">
import type { Resources } from '../../api/workspaces';
import { sizeRule } from '../limits/limits';

// CPU, memory and storage of a workspace with the template's defaults and limits in the help
// text (NF-08). The server checks the limits (FP5-F-12); its answer appears in the preview.
const model = defineModel<Resources>({ required: true });
defineProps<{
  defaults?: Resources;
  limits: Resources;
  // The current size: storage can only grow.
  minStorage?: string;
  storageLocked?: string;
}>();
</script>

<template>
  <div class="d-flex flex-wrap ga-3">
    <v-text-field
      v-model="model.cpu"
      label="CPU"
      :hint="`Cores, e.g. 2 or 500m.${defaults ? ` Default ${defaults.cpu}, at most` : ' At most'} ${limits.cpu}.`"
      persistent-hint
      class="resource-field"
      data-testid="field-cpu"
    />
    <v-text-field
      v-model="model.memory"
      label="Memory"
      :rules="[sizeRule('4Gi')]"
      :hint="`E.g. 4Gi.${defaults ? ` Default ${defaults.memory}, at most` : ' At most'} ${limits.memory}.`"
      persistent-hint
      class="resource-field"
      data-testid="field-memory"
    />
    <v-text-field
      v-model="model.storage"
      label="Storage"
      :rules="[sizeRule('20Gi')]"
      :disabled="!!storageLocked"
      :hint="
        storageLocked ||
        `Home volume, e.g. 20Gi.${defaults ? ` Default ${defaults.storage},` : ''}${
          minStorage ? ` ${defaults ? 'at' : 'At'} least ${minStorage} (it can only grow),` : ''
        } ${defaults || minStorage ? 'at' : 'At'} most ${limits.storage}.`
      "
      persistent-hint
      class="resource-field"
      data-testid="field-storage"
    />
  </div>
</template>

<style scoped>
.resource-field {
  flex: 1 1 160px;
  /* Not as high as a neighbor with a longer hint. */
  align-self: flex-start;
}
</style>
