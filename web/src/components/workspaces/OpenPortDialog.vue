<script setup lang="ts">
import { mdiOpenInNew } from '@mdi/js';
import { computed, ref, watch } from 'vue';
import type { Workspace } from '../../api/workspaces';
import { parsePort, portRule, portUrl } from './ports';

// Opens a dev server of a running workspace at the address of its port (FP10-F-09, ADR-0024).
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ workspace: Workspace | null }>();

const port = ref('');
const url = computed(() => {
  const n = parsePort(port.value);
  return props.workspace && n !== null ? portUrl(props.workspace, n) : '';
});

watch(open, (value) => {
  if (value) port.value = '';
});

function openPort(): void {
  if (!url.value) return;
  window.open(url.value, '_blank', 'noopener');
  open.value = false;
}
</script>

<template>
  <v-dialog v-model="open" max-width="560">
    <v-card v-if="workspace" :title="`Open a port of ${workspace.name}`" data-testid="port-dialog">
      <v-form @submit.prevent="openPort">
        <v-card-text>
          <p class="mb-4">
            Opens a server that runs in the workspace, such as a dev server, at an address of its
            own. Only the workspace's owner and admins can open it.
          </p>
          <v-text-field
            v-model="port"
            label="Port"
            hint="The port the server listens on in the workspace, 1 to 65535, e.g. 8000. No default; 8080 is VS Code itself."
            persistent-hint
            inputmode="numeric"
            autocomplete="off"
            autofocus
            :rules="[portRule]"
            data-testid="port"
          />
          <div v-if="url" class="text-body-medium mt-4" data-testid="port-preview">
            Address: <code>{{ url }}</code>
          </div>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="open = false">Cancel</v-btn>
          <v-btn
            type="submit"
            color="primary"
            :prepend-icon="mdiOpenInNew"
            :disabled="!url"
            data-testid="open-port"
          >
            Open
          </v-btn>
        </v-card-actions>
      </v-form>
    </v-card>
  </v-dialog>
</template>
