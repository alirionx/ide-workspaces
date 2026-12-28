<script setup lang="ts">
import { mdiCheck, mdiContentCopy } from '@mdi/js';
import { ref, watch } from 'vue';

// Shows the generated encryption password exactly once (FP14-F-02); closing needs the
// confirmation that it is stored.
const props = defineProps<{ password: string }>();
const emit = defineEmits<{ stored: [] }>();

const confirmed = ref(false);
const copied = ref(false);

watch(
  () => props.password,
  () => {
    confirmed.value = copied.value = false;
  },
);

async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(props.password);
    copied.value = true;
  } catch {
    // Without clipboard access the user selects the text.
  }
}
</script>

<template>
  <v-dialog :model-value="password !== ''" max-width="560" persistent>
    <v-card title="Store your encryption password">
      <v-card-text>
        <v-alert type="warning" variant="tonal" class="mb-4">
          This password is shown only now. Without it nobody can restore your backups once this
          cluster or your target is gone. Keep it in a password manager, not in a workspace.
        </v-alert>
        <div class="d-flex align-center ga-2 mb-3">
          <code class="text-body-large pa-2 flex-grow-1" data-testid="backup-password">{{
            password
          }}</code>
          <v-btn
            :icon="copied ? mdiCheck : mdiContentCopy"
            variant="text"
            aria-label="Copy the password"
            @click="copy"
          />
        </div>
        <v-checkbox
          v-model="confirmed"
          label="I have stored the password"
          hint="Default: off."
          persistent-hint
          data-testid="password-stored"
        />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn
          color="primary"
          :disabled="!confirmed"
          data-testid="close-password"
          @click="emit('stored')"
          >Done</v-btn
        >
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
