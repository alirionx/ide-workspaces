<script setup lang="ts">
import ErrorAlert from '../ErrorAlert.vue';

// One setting of the Settings page: where its value comes from, the Helm value, and the way back to
// it (FP9-F-22).
defineProps<{
  title: string;
  // The value to change it in the Helm values.
  helmKey: string;
  helmText: string;
  changed: boolean;
  dirty: boolean;
  valid: boolean;
  busy: boolean;
  error: unknown;
}>();
const emit = defineEmits<{ save: []; reset: [] }>();
</script>

<template>
  <v-card class="mb-6">
    <v-form @submit.prevent="emit('save')">
      <v-card-title class="d-flex align-center ga-3">
        {{ title }}
        <v-chip size="small" label :color="changed ? 'primary' : undefined" data-testid="source">
          {{ changed ? 'Changed here' : 'From the Helm values' }}
        </v-chip>
      </v-card-title>
      <v-card-text>
        <slot />
        <p class="text-body-small text-medium-emphasis mt-4" data-testid="helm-value">
          Helm value <code>{{ helmKey }}</code>: {{ helmText }}.
          <template v-if="changed">
            It does not apply, also after a Helm upgrade, until you reset this setting.
          </template>
        </p>
        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn
          v-if="changed"
          variant="text"
          :disabled="busy"
          data-testid="reset"
          @click="emit('reset')"
        >
          Reset to the Helm value
        </v-btn>
        <v-btn
          type="submit"
          color="primary"
          :loading="busy"
          :disabled="!dirty || !valid"
          data-testid="save"
        >
          Save
        </v-btn>
      </v-card-actions>
    </v-form>
  </v-card>
</template>
