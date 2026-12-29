<script setup lang="ts">
import { quantityRule, sizeRule, workspacesRule, type LimitsForm } from './limits';

// The four limits as text fields; an empty one is unlimited (FP9-F-01). They are checked at once, so
// a stored value that is not valid explains why Save is off.
const model = defineModel<LimitsForm>({ required: true });
</script>

<template>
  <div class="d-flex flex-wrap ga-3">
    <v-text-field
      v-model="model.workspaces"
      label="Workspaces"
      placeholder="unlimited"
      persistent-placeholder
      :rules="[workspacesRule]"
      validate-on="eager"
      hint="Also stopped ones; 0 allows none. Default: unlimited."
      persistent-hint
      class="limit-field"
      data-testid="limit-workspaces"
    />
    <v-text-field
      v-model="model.cpu"
      label="CPU"
      placeholder="unlimited"
      persistent-placeholder
      :rules="[quantityRule('8')]"
      validate-on="eager"
      hint="Total of the running workspaces, e.g. 8. Default: unlimited."
      persistent-hint
      class="limit-field"
      data-testid="limit-cpu"
    />
    <v-text-field
      v-model="model.memory"
      label="Memory"
      placeholder="unlimited"
      persistent-placeholder
      :rules="[sizeRule('16Gi')]"
      validate-on="eager"
      hint="Total of the running workspaces, e.g. 16Gi. Default: unlimited."
      persistent-hint
      class="limit-field"
      data-testid="limit-memory"
    />
    <v-text-field
      v-model="model.storage"
      label="Storage"
      placeholder="unlimited"
      persistent-placeholder
      :rules="[sizeRule('100Gi')]"
      validate-on="eager"
      hint="All home volumes, also retained ones, e.g. 100Gi. Default: unlimited."
      persistent-hint
      class="limit-field"
      data-testid="limit-storage"
    />
  </div>
</template>

<style scoped>
.limit-field {
  flex: 1 1 220px;
  align-self: flex-start;
}
</style>
