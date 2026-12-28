<script setup lang="ts">
import {
  mdiArchiveArrowDownOutline,
  mdiArchiveArrowUpOutline,
  mdiDelete,
  mdiDotsVertical,
  mdiPencil,
  mdiPlus,
  mdiRefresh,
} from '@mdi/js';
import { onMounted, ref } from 'vue';
import { templatesApi, type AdminTemplate } from '../api/templates';
import ErrorAlert from '../components/ErrorAlert.vue';
import PageHeader from '../components/PageHeader.vue';
import TemplateDialog from '../components/templates/TemplateDialog.vue';
import { dockerLabel, shortImage } from '../components/workspaces/phase';

// The template administration for admins (FP8-F-07 to FP8-F-09): templates of the chart are
// read-only (FP8-F-08); a template in use can be deprecated but not deleted. The server enforces
// both; the page only hides what would be refused.
const templates = ref<AdminTemplate[]>([]);
const loading = ref(false);
const error = ref<unknown>(null);
const search = ref('');
const notice = ref('');
const busy = ref<string | null>(null);

const selected = ref<AdminTemplate | null>(null);
const dialogOpen = ref(false);
const toDelete = ref<AdminTemplate | null>(null);
const deleteError = ref<unknown>(null);

const headers = [
  { title: 'Name', key: 'name' },
  { title: 'Image', key: 'image', sortable: false },
  { title: 'Defaults', key: 'defaults', sortable: false },
  { title: 'Limits', key: 'limits', sortable: false },
  { title: 'Workspaces', key: 'workspaces' },
  { title: 'Status', key: 'status', sortable: false },
  { title: '', key: 'actions', sortable: false, align: 'end' as const },
];

async function load(): Promise<void> {
  loading.value = true;
  error.value = null;
  try {
    templates.value = await templatesApi.list();
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
}
onMounted(load);

function replace(t: AdminTemplate): void {
  const i = templates.value.findIndex((x) => x.name === t.name);
  if (i >= 0) templates.value[i] = t;
  else templates.value = [...templates.value, t].sort((a, b) => a.name.localeCompare(b.name));
}

function edit(t: AdminTemplate | null): void {
  selected.value = t;
  dialogOpen.value = true;
}

function saved(t: AdminTemplate): void {
  replace(t);
  notice.value = selected.value ? `Saved ${t.name}.` : `Created ${t.name}.`;
}

async function setDeprecated(t: AdminTemplate, deprecated: boolean): Promise<void> {
  busy.value = t.name;
  error.value = null;
  try {
    replace(await templatesApi.update(t.name, { deprecated }));
    notice.value = deprecated
      ? `Deprecated ${t.name}; it is no longer offered for new workspaces.`
      : `Restored ${t.name}.`;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = null;
  }
}

async function remove(): Promise<void> {
  if (!toDelete.value) return;
  deleteError.value = null;
  try {
    await templatesApi.remove(toDelete.value.name);
    templates.value = templates.value.filter((t) => t.name !== toDelete.value?.name);
    notice.value = `Deleted ${toDelete.value.name}.`;
    toDelete.value = null;
  } catch (e) {
    deleteError.value = e;
  }
}

function triple(r: { cpu: string; memory: string; storage: string }): string {
  return `${r.cpu} CPU · ${r.memory} · ${r.storage}`;
}
</script>

<template>
  <PageHeader title="Templates" subtitle="What users choose from when they create a workspace">
    <v-text-field
      v-model="search"
      label="Search"
      density="compact"
      hide-details
      clearable
      max-width="260"
    />
    <v-btn :icon="mdiRefresh" variant="text" aria-label="Reload the templates" @click="load" />
    <v-btn color="primary" :prepend-icon="mdiPlus" data-testid="new-template" @click="edit(null)">
      New template
    </v-btn>
  </PageHeader>

  <ErrorAlert :error="error" class="mb-4" />

  <v-data-table
    :headers="headers"
    :items="templates"
    :search="search ?? ''"
    :loading="loading"
    item-value="name"
    density="comfortable"
    data-testid="templates-table"
  >
    <template #[`item.name`]="{ item }">
      <div class="font-weight-medium" :data-testid="`template-${item.name}`">
        {{ item.displayName }}
      </div>
      <div class="text-body-small text-medium-emphasis">
        {{ item.name }}<template v-if="item.description"> · {{ item.description }}</template>
      </div>
    </template>
    <template #[`item.image`]="{ item }">
      <code :title="item.image">{{ shortImage(item.image) }}</code>
    </template>
    <template #[`item.defaults`]="{ item }">{{ triple(item.defaults) }}</template>
    <template #[`item.limits`]="{ item }">{{ triple(item.limits) }}</template>
    <template #[`item.status`]="{ item }">
      <div class="d-flex flex-wrap ga-1">
        <v-chip
          v-if="item.managedByHelm"
          size="small"
          label
          title="Installed with the Helm chart: change it in the values (workspaceTemplates)."
          data-testid="helm"
        >
          Managed by Helm
        </v-chip>
        <v-chip v-if="item.deprecated" size="small" label color="warning" data-testid="deprecated">
          Deprecated
        </v-chip>
        <v-chip
          v-if="item.docker"
          size="small"
          label
          color="info"
          variant="tonal"
          :title="dockerLabel(item.docker)"
          data-testid="docker"
        >
          Docker
        </v-chip>
        <span v-if="!item.managedByHelm && !item.deprecated">Active</span>
      </div>
    </template>
    <template #[`item.actions`]="{ item }">
      <v-menu v-if="!item.managedByHelm">
        <template #activator="{ props }">
          <v-btn
            v-bind="props"
            :icon="mdiDotsVertical"
            variant="text"
            size="small"
            :loading="busy === item.name"
            :aria-label="`Actions for ${item.name}`"
            :data-testid="`actions-${item.name}`"
          />
        </template>
        <v-list density="compact">
          <v-list-item :prepend-icon="mdiPencil" title="Edit" @click="edit(item)" />
          <v-list-item
            v-if="!item.deprecated"
            :prepend-icon="mdiArchiveArrowDownOutline"
            title="Deprecate"
            subtitle="No longer offered for new workspaces"
            data-testid="deprecate"
            @click="setDeprecated(item, true)"
          />
          <v-list-item
            v-else
            :prepend-icon="mdiArchiveArrowUpOutline"
            title="Restore"
            data-testid="restore"
            @click="setDeprecated(item, false)"
          />
          <v-list-item
            :prepend-icon="mdiDelete"
            title="Delete"
            base-color="error"
            :disabled="item.workspaces > 0"
            :subtitle="item.workspaces > 0 ? `Used by ${item.workspaces} workspace(s)` : undefined"
            data-testid="delete"
            @click="
              toDelete = item;
              deleteError = null;
            "
          />
        </v-list>
      </v-menu>
    </template>
  </v-data-table>

  <TemplateDialog v-model="dialogOpen" :template="selected" @saved="saved" />

  <v-dialog
    :model-value="toDelete !== null"
    max-width="460"
    @update:model-value="(v: boolean) => !v && (toDelete = null)"
  >
    <v-card v-if="toDelete" :title="`Delete the template ${toDelete.name}?`">
      <v-card-text>
        <p>No workspace uses it; it disappears from the create wizard.</p>
        <ErrorAlert :error="deleteError" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="toDelete = null">Cancel</v-btn>
        <v-btn color="error" data-testid="confirm-delete-template" @click="remove">Delete</v-btn>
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
