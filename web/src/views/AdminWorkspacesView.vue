<script setup lang="ts">
import {
  mdiDatabaseOutline,
  mdiDelete,
  mdiOpenInNew,
  mdiPlay,
  mdiPlus,
  mdiRecycle,
  mdiStop,
} from '@mdi/js';
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { workspacesApiFor, type Phase, type Volume, type Workspace } from '../api/workspaces';
import ErrorAlert from '../components/ErrorAlert.vue';
import PageHeader from '../components/PageHeader.vue';
import ChangeWorkspaceDialog, {
  type ChangeMode,
} from '../components/workspaces/ChangeWorkspaceDialog.vue';
import CreateWorkspaceDialog from '../components/workspaces/CreateWorkspaceDialog.vue';
import DeleteWorkspaceDialog from '../components/workspaces/DeleteWorkspaceDialog.vue';
import DiagnosticsDialog from '../components/workspaces/DiagnosticsDialog.vue';
import WorkspaceMenu from '../components/workspaces/WorkspaceMenu.vue';
import OpenPortDialog from '../components/workspaces/OpenPortDialog.vue';
import YamlDialog from '../components/workspaces/YamlDialog.vue';
import { idleInfo } from '../components/workspaces/idle';
import { phaseInfo, shortImage } from '../components/workspaces/phase';
import { useAdminWorkspacesStore, useWorkspacesStore } from '../stores/workspaces';

// All workspaces of all users for admins (FP8-F-02), live through the admins' event stream, with
// the actions and dialogs of the dashboard (FP8-F-03), workspaces for other users (FP8-F-04) and
// the retained volumes of one user (FP8-F-05). The server checks the admin role on every call.
const store = useAdminWorkspacesStore();
const templates = useWorkspacesStore();

const error = ref<unknown>(null);
const notice = ref('');
const busy = ref<string | null>(null);

const owner = ref<string | null>(null);
const phase = ref<Phase | null>(null);
const template = ref<string | null>(null);
const search = ref('');

const selected = ref<Workspace | null>(null);
const createOpen = ref(false);
const createFor = ref<string | undefined>(undefined);
const reuse = ref<string | undefined>(undefined);
const changeOpen = ref(false);
const changeMode = ref<ChangeMode>('resources');
const deleteOpen = ref(false);
const diagnosticsOpen = ref(false);
const yamlOpen = ref(false);
const portOpen = ref(false);
const confirm = ref<{ action: 'stop' | 'restart'; ws: Workspace } | null>(null);

const volumes = ref<Volume[]>([]);
const volumeToDelete = ref<Volume | null>(null);
const volumeError = ref<unknown>(null);

const phases: Phase[] = ['Pending', 'Starting', 'Running', 'Stopping', 'Stopped', 'Failed'];

const headers = [
  { title: 'Owner', key: 'owner' },
  { title: 'Name', key: 'name' },
  { title: 'Status', key: 'phase' },
  { title: 'Template', key: 'template' },
  { title: 'Image', key: 'image', sortable: false },
  { title: 'Resources', key: 'resources', sortable: false },
  { title: 'Created', key: 'createdAt' },
  { title: '', key: 'actions', sortable: false, align: 'end' as const },
];

const streamLabel = computed(() =>
  store.state === 'live' ? 'Live' : store.state === 'connecting' ? 'Connecting…' : 'Reconnecting…',
);

const owners = computed(() => [...new Set(store.items.map((w) => w.owner))].sort());
const templateNames = computed(() => [...new Set(store.items.map((w) => w.template))].sort());

const filtered = computed(() =>
  store.items.filter(
    (w) =>
      (!owner.value || w.owner === owner.value) &&
      (!phase.value || w.phase === phase.value) &&
      (!template.value || w.template === template.value),
  ),
);

onMounted(async () => {
  store.connect();
  try {
    await templates.loadTemplates();
  } catch (e) {
    error.value = e;
  }
});
onBeforeUnmount(() => store.disconnect());

// The retained volumes of the user in the owner filter (FP8-F-05).
async function loadVolumes(): Promise<void> {
  volumes.value = [];
  if (!owner.value) return;
  try {
    volumes.value = await workspacesApiFor(owner.value).volumes();
  } catch (e) {
    error.value = e;
  }
}
watch(owner, () => void loadVolumes());

function key(ws: Workspace): string {
  return `${ws.owner}/${ws.name}`;
}

function templateName(name: string): string {
  return templates.templateByName.get(name)?.displayName ?? name;
}

function openCreate(forOwner?: string, volume?: string): void {
  createFor.value = forOwner;
  reuse.value = volume;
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
  busy.value = key(ws);
  error.value = null;
  confirm.value = null;
  try {
    const api = workspacesApiFor(ws.owner);
    const result =
      action === 'restart'
        ? await api.restart(ws.name)
        : await api.update(ws.name, { running: action === 'start' });
    store.upsert(result);
    notice.value =
      { start: 'Starting', stop: 'Stopping', restart: 'Restarting' }[action] + ` ${key(ws)}.`;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = null;
  }
}

function created(ws: Workspace): void {
  store.upsert(ws);
  notice.value = `Created ${key(ws)}; it is starting.`;
  if (ws.owner === owner.value) void loadVolumes();
}

function changed(ws: Workspace): void {
  store.upsert(ws);
  notice.value = `Changed ${key(ws)}.`;
}

function deleted(name: string, deleteData: boolean): void {
  const who = selected.value?.owner ?? '';
  notice.value = deleteData
    ? `Deleting ${who}/${name} with its data.`
    : `Deleting ${who}/${name}; its home volume is kept.`;
}

async function deleteVolume(): Promise<void> {
  if (!volumeToDelete.value || !owner.value) return;
  volumeError.value = null;
  try {
    await workspacesApiFor(owner.value).removeVolume(volumeToDelete.value.name);
    notice.value = `Deleted the retained volume ${owner.value}/${volumeToDelete.value.name}.`;
    volumeToDelete.value = null;
    await loadVolumes();
  } catch (e) {
    volumeError.value = e;
  }
}

function formatDate(value?: string): string {
  return value ? new Date(value).toLocaleString() : 'unknown';
}
</script>

<template>
  <PageHeader title="All workspaces" subtitle="The workspaces and retained volumes of every user">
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

  <div class="d-flex flex-wrap ga-3 mb-4">
    <v-select
      v-model="owner"
      :items="owners"
      label="Owner"
      density="compact"
      hide-details
      clearable
      max-width="220"
      data-testid="filter-owner"
    />
    <v-select
      v-model="phase"
      :items="phases"
      label="Status"
      density="compact"
      hide-details
      clearable
      max-width="180"
      data-testid="filter-phase"
    />
    <v-select
      v-model="template"
      :items="templateNames.map((t) => ({ title: templateName(t), value: t }))"
      label="Template"
      density="compact"
      hide-details
      clearable
      max-width="220"
      data-testid="filter-template"
    />
    <v-text-field
      v-model="search"
      label="Search"
      density="compact"
      hide-details
      clearable
      max-width="260"
      data-testid="search"
    />
  </div>

  <ErrorAlert :error="error" class="mb-4" />

  <v-data-table
    :headers="headers"
    :items="filtered"
    :search="search ?? ''"
    :loading="!store.loaded"
    :item-value="key"
    density="comfortable"
    no-data-text="No workspaces match."
    data-testid="all-workspaces"
  >
    <template #[`item.name`]="{ item }">
      <div class="font-weight-medium" :data-testid="`row-${key(item)}`">{{ item.name }}</div>
      <div class="text-body-small text-medium-emphasis">{{ item.host }}</div>
    </template>
    <template #[`item.phase`]="{ item }">
      <div class="d-flex flex-wrap ga-1">
        <v-chip size="small" label :color="phaseInfo(item).color" data-testid="phase">
          {{ phaseInfo(item).label }}
        </v-chip>
        <v-chip
          v-if="item.updateAvailable && !item.deleting"
          size="small"
          label
          color="primary"
          variant="tonal"
        >
          Update available
        </v-chip>
      </div>
      <div
        v-if="idleInfo(item)"
        class="text-body-small text-medium-emphasis"
        :title="item.idle?.message"
        data-testid="idle-info"
      >
        {{ idleInfo(item) }}{{ item.idle?.message ? ' (last use unknown)' : '' }}
      </div>
    </template>
    <template #[`item.template`]="{ item }">
      {{ templateName(item.template) }}
      <v-chip
        v-if="item.templateDeprecated"
        size="x-small"
        label
        color="warning"
        variant="tonal"
        class="ml-1"
      >
        deprecated
      </v-chip>
    </template>
    <template #[`item.image`]="{ item }">
      <code :title="item.image">{{ shortImage(item.image) }}</code>
    </template>
    <template #[`item.resources`]="{ item }">
      {{ item.resources.cpu }} CPU · {{ item.resources.memory }} · {{ item.resources.storage }}
    </template>
    <template #[`item.createdAt`]="{ item }">{{ formatDate(item.createdAt) }}</template>
    <template #[`item.actions`]="{ item }">
      <div class="d-flex justify-end align-center">
        <v-btn
          :icon="mdiOpenInNew"
          variant="text"
          size="small"
          :href="item.url"
          target="_blank"
          rel="noopener"
          :disabled="item.phase !== 'Running' || item.deleting"
          :aria-label="`Open ${key(item)}`"
        />
        <v-btn
          v-if="!item.running"
          :icon="mdiPlay"
          variant="text"
          size="small"
          :loading="busy === key(item)"
          :disabled="item.deleting"
          :aria-label="`Start ${key(item)}`"
          data-testid="start"
          @click="run(item, 'start')"
        />
        <v-btn
          v-else
          :icon="mdiStop"
          variant="text"
          size="small"
          :loading="busy === key(item)"
          :disabled="item.deleting"
          :aria-label="`Stop ${key(item)}`"
          data-testid="stop"
          @click="confirm = { action: 'stop', ws: item }"
        />
        <WorkspaceMenu
          :workspace="item"
          size="small"
          @restart="confirm = { action: 'restart', ws: item }"
          @change="(mode) => openChange(item, mode)"
          @diagnostics="openDialog(item, 'diagnostics')"
          @yaml="openDialog(item, 'yaml')"
          @port="openDialog(item, 'port')"
          @delete="openDialog(item, 'delete')"
        />
      </div>
    </template>
  </v-data-table>

  <template v-if="owner && volumes.length > 0">
    <h2 class="text-title-large mt-8 mb-2">Retained volumes of {{ owner }}</h2>
    <v-list border rounded data-testid="volumes">
      <v-list-item
        v-for="v in volumes"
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
            @click="openCreate(owner, v.name)"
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

  <CreateWorkspaceDialog
    v-model="createOpen"
    :owner="createFor"
    :choose-owner="!createFor"
    :reuse="reuse"
    @created="created"
  />
  <ChangeWorkspaceDialog
    v-model="changeOpen"
    :workspace="selected"
    :owner="selected?.owner"
    :mode="changeMode"
    @changed="changed"
  />
  <DeleteWorkspaceDialog
    v-model="deleteOpen"
    :workspace="selected"
    :owner="selected?.owner"
    @deleted="deleted"
  />
  <DiagnosticsDialog v-model="diagnosticsOpen" :workspace="selected" :owner="selected?.owner" />
  <OpenPortDialog v-model="portOpen" :workspace="selected" />
  <YamlDialog v-model="yamlOpen" :workspace="selected" :owner="selected?.owner" />

  <v-dialog
    :model-value="confirm !== null"
    max-width="460"
    @update:model-value="(v: boolean) => !v && (confirm = null)"
  >
    <v-card
      v-if="confirm"
      :title="`${confirm.action === 'stop' ? 'Stop' : 'Restart'} ${key(confirm.ws)}?`"
    >
      <v-card-text>
        The editors and terminals {{ confirm.ws.owner }} has open in this workspace disconnect and
        running processes end. Files in the home directory stay.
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
    <v-card v-if="volumeToDelete" :title="`Delete the volume ${owner}/${volumeToDelete.name}?`">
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
