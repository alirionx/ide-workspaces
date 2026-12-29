<script setup lang="ts">
import { mdiDatabaseOutline, mdiDelete, mdiPlus, mdiRecycle } from '@mdi/js';
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { ApiError } from '../api/client';
import { limitsApi, type LimitsInfo } from '../api/limits';
import { workspacesApi, type Volume, type Workspace } from '../api/workspaces';
import { backupsApi } from '../api/backups';
import ErrorAlert from '../components/ErrorAlert.vue';
import LimitsUse from '../components/limits/LimitsUse.vue';
import PageHeader from '../components/PageHeader.vue';
import ChangeWorkspaceDialog, {
  type ChangeMode,
} from '../components/workspaces/ChangeWorkspaceDialog.vue';
import CreateWorkspaceDialog from '../components/workspaces/CreateWorkspaceDialog.vue';
import DeleteWorkspaceDialog from '../components/workspaces/DeleteWorkspaceDialog.vue';
import DiagnosticsDialog from '../components/workspaces/DiagnosticsDialog.vue';
import WorkspaceCard from '../components/workspaces/WorkspaceCard.vue';
import OpenPortDialog from '../components/workspaces/OpenPortDialog.vue';
import YamlDialog from '../components/workspaces/YamlDialog.vue';
import { useWorkspacesStore } from '../stores/workspaces';

// The dashboard of the signed-in user's workspaces (FP5-F-02), live through the event stream
// (FP5-F-10), with the retained home volumes (FP5-F-09).
const store = useWorkspacesStore();

const error = ref<unknown>(null);
const notice = ref('');
const busy = ref<string | null>(null);

const selected = ref<Workspace | null>(null);
const createOpen = ref(false);
const reuse = ref<string | undefined>(undefined);
const changeOpen = ref(false);
const changeMode = ref<ChangeMode>('resources');
const deleteOpen = ref(false);
const diagnosticsOpen = ref(false);
const yamlOpen = ref(false);
const portOpen = ref(false);

// Stop and restart end open editors and terminals: ask first (FP5-F-04).
const confirm = ref<{ action: 'stop' | 'restart'; ws: Workspace } | null>(null);
const volumeToDelete = ref<Volume | null>(null);
const volumeError = ref<unknown>(null);

// What the user has in use of the limits (FP9-F-12), read again when a workspace or volume changed.
const limits = ref<LimitsInfo | null>(null);
// The start or restart a limit refused, shown on the card (FP9-F-14).
const refused = ref<{ name: string; message: string } | null>(null);
const counted = computed(() =>
  JSON.stringify([
    store.items.map((w) => [w.name, w.running, w.deleting, w.resources, w.docker]),
    store.volumes.map((v) => [v.name, v.size]),
  ]),
);
watch(counted, () => void loadLimits());

async function loadLimits(): Promise<void> {
  try {
    limits.value = await limitsApi.get();
  } catch {
    // Only informative; the server checks every change.
  }
}

const streamLabel = computed(() =>
  store.state === 'live' ? 'Live' : store.state === 'connecting' ? 'Connecting…' : 'Reconnecting…',
);

onMounted(async () => {
  store.connect();
  void loadLimits();
  try {
    await Promise.all([store.loadTemplates(), store.loadVolumes()]);
  } catch (e) {
    error.value = e;
  }
});
onBeforeUnmount(() => store.disconnect());

function templateName(ws: Workspace): string | undefined {
  return store.templateByName.get(ws.template)?.displayName;
}

function openCreate(name?: string): void {
  reuse.value = name;
  createOpen.value = true;
}

function openDialog(ws: Workspace, dialog: 'delete' | 'diagnostics' | 'yaml' | 'port'): void {
  selected.value = ws;
  ({ delete: deleteOpen, diagnostics: diagnosticsOpen, yaml: yamlOpen, port: portOpen })[
    dialog
  ].value = true;
}

function openChange(ws: Workspace, mode: ChangeMode): void {
  selected.value = ws;
  changeMode.value = mode;
  changeOpen.value = true;
}

async function run(ws: Workspace, action: 'start' | 'stop' | 'restart'): Promise<void> {
  busy.value = ws.name;
  error.value = refused.value = null;
  confirm.value = null;
  try {
    const result =
      action === 'restart'
        ? await workspacesApi.restart(ws.name)
        : await workspacesApi.update(ws.name, { running: action === 'start' });
    store.upsert(result);
    notice.value =
      { start: 'Starting', stop: 'Stopping', restart: 'Restarting' }[action] + ` ${ws.name}.`;
  } catch (e) {
    if (e instanceof ApiError && e.code === 'limit_exceeded') {
      refused.value = { name: ws.name, message: `Cannot ${action} it: ${e.message}.` };
      void loadLimits();
    } else {
      error.value = e;
    }
  } finally {
    busy.value = null;
  }
}

// The card follows through the event stream once the operator takes the backup up (FP14-F-05).
async function backUp(ws: Workspace): Promise<void> {
  error.value = null;
  try {
    await backupsApi.create(ws.name);
    notice.value = `Backing up ${ws.name}; it keeps running.`;
  } catch (e) {
    error.value = e;
  }
}

function created(ws: Workspace): void {
  store.upsert(ws);
  notice.value = `Created ${ws.name}; it is starting.`;
}

function changed(ws: Workspace): void {
  store.upsert(ws);
  notice.value = `Changed ${ws.name}.`;
}

function deleted(name: string, deleteData: boolean): void {
  notice.value = deleteData
    ? `Deleting ${name} with its data.`
    : `Deleting ${name}; its home volume is kept.`;
}

async function deleteVolume(): Promise<void> {
  if (!volumeToDelete.value) return;
  volumeError.value = null;
  try {
    await workspacesApi.removeVolume(volumeToDelete.value.name);
    notice.value = `Deleted the retained volume ${volumeToDelete.value.name}.`;
    volumeToDelete.value = null;
    await store.loadVolumes();
  } catch (e) {
    volumeError.value = e;
  }
}

function formatDate(value?: string): string {
  return value ? new Date(value).toLocaleString() : 'unknown';
}
</script>

<template>
  <PageHeader title="Workspaces" subtitle="Your development environments in the browser">
    <template #append>
      <v-chip
        size="small"
        label
        :color="store.state === 'live' ? 'success' : 'warning'"
        variant="tonal"
        data-testid="stream-state"
      >
        {{ streamLabel }}
      </v-chip>
    </template>
    <v-btn color="primary" :prepend-icon="mdiPlus" data-testid="new" @click="openCreate()">
      New workspace
    </v-btn>
  </PageHeader>

  <ErrorAlert :error="error" class="mb-4" />

  <LimitsUse :info="limits" />

  <v-progress-linear v-if="!store.loaded" indeterminate class="mb-4" />
  <v-empty-state
    v-else-if="store.items.length === 0"
    title="No workspaces yet"
    text="A workspace is VS Code in your browser with a terminal and a home directory that survives restarts."
    data-testid="empty"
  >
    <template #actions>
      <v-btn color="primary" :prepend-icon="mdiPlus" @click="openCreate()">New workspace</v-btn>
    </template>
  </v-empty-state>

  <v-row v-else data-testid="workspaces">
    <v-col v-for="ws in store.items" :key="ws.name" cols="12" md="6" xl="4">
      <WorkspaceCard
        :workspace="ws"
        :template-name="templateName(ws)"
        :busy="busy === ws.name"
        :refused="refused?.name === ws.name ? refused.message : undefined"
        @start="run(ws, 'start')"
        @stop="confirm = { action: 'stop', ws }"
        @restart="confirm = { action: 'restart', ws }"
        @change="(mode) => openChange(ws, mode)"
        @backup="backUp(ws)"
        @diagnostics="openDialog(ws, 'diagnostics')"
        @yaml="openDialog(ws, 'yaml')"
        @port="openDialog(ws, 'port')"
        @delete="openDialog(ws, 'delete')"
      />
    </v-col>
  </v-row>

  <template v-if="store.volumes.length > 0">
    <h2 class="text-title-large mt-8 mb-2">Retained volumes</h2>
    <p class="text-body-medium mb-3">
      Home volumes of deleted workspaces. A new workspace of the same name can reuse one; delete
      those you no longer need.
    </p>
    <v-list border rounded data-testid="volumes">
      <v-list-item
        v-for="v in store.volumes"
        :key="v.name"
        :prepend-icon="mdiDatabaseOutline"
        :title="v.name"
        :subtitle="`${v.size} · kept since ${formatDate(v.retainedAt)}`"
      >
        <template #append>
          <v-btn
            variant="text"
            :prepend-icon="mdiRecycle"
            :data-testid="`reuse-${v.name}`"
            @click="openCreate(v.name)"
          >
            Reuse
          </v-btn>
          <v-btn
            variant="text"
            color="error"
            :prepend-icon="mdiDelete"
            :data-testid="`delete-volume-${v.name}`"
            @click="
              volumeToDelete = v;
              volumeError = null;
            "
          >
            Delete
          </v-btn>
        </template>
      </v-list-item>
    </v-list>
  </template>

  <CreateWorkspaceDialog v-model="createOpen" :reuse="reuse" @created="created" />
  <ChangeWorkspaceDialog
    v-model="changeOpen"
    :workspace="selected"
    :mode="changeMode"
    @changed="changed"
  />
  <DeleteWorkspaceDialog v-model="deleteOpen" :workspace="selected" @deleted="deleted" />
  <DiagnosticsDialog v-model="diagnosticsOpen" :workspace="selected" />
  <OpenPortDialog v-model="portOpen" :workspace="selected" />
  <YamlDialog v-model="yamlOpen" :workspace="selected" />

  <v-dialog
    :model-value="confirm !== null"
    max-width="460"
    @update:model-value="(v: boolean) => !v && (confirm = null)"
  >
    <v-card
      v-if="confirm"
      :title="`${confirm.action === 'stop' ? 'Stop' : 'Restart'} ${confirm.ws.name}?`"
    >
      <v-card-text>
        Open editors and terminals of this workspace disconnect and running processes end. Files in
        your home directory stay.
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="confirm = null">Cancel</v-btn>
        <v-btn color="primary" data-testid="confirm" @click="run(confirm.ws, confirm.action)">
          {{ confirm.action === 'stop' ? 'Stop' : 'Restart' }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>

  <v-dialog
    :model-value="volumeToDelete !== null"
    max-width="460"
    @update:model-value="(v: boolean) => !v && (volumeToDelete = null)"
  >
    <v-card v-if="volumeToDelete" :title="`Delete the volume ${volumeToDelete.name}?`">
      <v-card-text>
        <p>All files on it ({{ volumeToDelete.size }}) are deleted for good.</p>
        <ErrorAlert :error="volumeError" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="volumeToDelete = null">Cancel</v-btn>
        <v-btn color="error" data-testid="confirm-volume" @click="deleteVolume">Delete</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>

  <v-snackbar
    :model-value="notice !== ''"
    :timeout="3000"
    color="success"
    @update:model-value="(v: boolean) => !v && (notice = '')"
  >
    {{ notice }}
  </v-snackbar>
</template>
