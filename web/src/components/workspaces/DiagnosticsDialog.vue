<script setup lang="ts">
import { mdiRefresh } from '@mdi/js';
import { ref, watch } from 'vue';
import {
  workspacesApiFor,
  type ContainerLog,
  type Diagnostics,
  type Workspace,
} from '../../api/workspaces';
import ErrorAlert from '../ErrorAlert.vue';

// Events of the workspace's resources and the last lines of its containers' logs (FP5-F-08).
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ workspace: Workspace | null; owner?: string }>();

const data = ref<Diagnostics | null>(null);
const loading = ref(false);
const error = ref<unknown>(null);

async function load(): Promise<void> {
  if (!props.workspace) return;
  loading.value = true;
  error.value = null;
  try {
    data.value = await workspacesApiFor(props.owner).diagnostics(props.workspace.name);
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
}

watch(open, (value) => {
  if (!value) return;
  data.value = null;
  void load();
});

// What each container of a workspace pod does; the Docker sidecar is an init container that keeps
// running (FP12-F-06).
const containerTitles: Record<string, string> = {
  'git-clone': 'First clone',
  dotfiles: 'Dotfiles',
  docker: 'Docker daemon',
  ide: 'code-server',
};

function logTitle(l: ContainerLog): string {
  return containerTitles[l.container] ?? (l.init ? 'Init container' : 'Container');
}

const headers = [
  { title: 'Last seen', key: 'lastSeen' },
  { title: 'Type', key: 'type' },
  { title: 'Reason', key: 'reason' },
  { title: 'Object', key: 'object' },
  { title: 'Message', key: 'message' },
];
</script>

<template>
  <v-dialog v-model="open" max-width="1100" scrollable>
    <v-card v-if="workspace" data-testid="diagnostics-dialog">
      <v-card-title class="d-flex align-center">
        Diagnostics: {{ workspace.name }}
        <v-spacer />
        <v-btn
          :icon="mdiRefresh"
          variant="text"
          :loading="loading"
          aria-label="Reload the diagnostics"
          @click="load"
        />
      </v-card-title>
      <v-card-text>
        <ErrorAlert :error="error" class="mb-3" />
        <template v-if="data">
          <h3 class="text-title-medium mb-2">Events</h3>
          <v-data-table
            :headers="headers"
            :items="data.events"
            density="compact"
            :items-per-page="10"
            no-data-text="No events: Kubernetes keeps them for about an hour."
            data-testid="events-table"
          >
            <template #[`item.lastSeen`]="{ item }">
              {{ new Date(item.lastSeen).toLocaleString() }}
            </template>
            <template #[`item.type`]="{ item }">
              <v-chip size="small" label :color="item.type === 'Warning' ? 'warning' : undefined">{{
                item.type
              }}</v-chip>
            </template>
            <template #[`item.message`]="{ item }">
              {{ item.message }}<span v-if="item.count > 1"> (×{{ item.count }})</span>
            </template>
          </v-data-table>

          <h3 class="text-title-medium mt-4 mb-2">Logs</h3>
          <p v-if="data.logs.length === 0" class="text-body-medium">
            No pod: the workspace is stopped or its pod was not created yet.
          </p>
          <v-expansion-panels v-else multiple variant="accordion" data-testid="logs">
            <v-expansion-panel v-for="l in data.logs" :key="l.container">
              <v-expansion-panel-title>
                {{ logTitle(l) }} · {{ l.container }}
              </v-expansion-panel-title>
              <v-expansion-panel-text>
                <v-alert v-if="l.error" type="info" variant="tonal" density="compact" class="mb-2">
                  {{ l.error }}
                </v-alert>
                <pre v-if="l.log" class="log">{{ l.log }}</pre>
              </v-expansion-panel-text>
            </v-expansion-panel>
          </v-expansion-panels>
        </template>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Close</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.log {
  max-height: 320px;
  overflow: auto;
  font-size: 12px;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
