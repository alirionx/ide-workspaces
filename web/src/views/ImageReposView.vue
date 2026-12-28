<script setup lang="ts">
import { mdiCog, mdiDotsVertical, mdiLinkOff, mdiPlus, mdiRefresh } from '@mdi/js';
import { onMounted, ref } from 'vue';
import { useRouter } from 'vue-router';
import { imagesApi, type BootstrapResult, type ImageRepo } from '../api/images';
import ErrorAlert from '../components/ErrorAlert.vue';
import PageHeader from '../components/PageHeader.vue';
import RepoDialog from '../components/images/RepoDialog.vue';

// The linked image repositories (FP11-F-02, FP11-F-08) for admins and image maintainers. A
// repository that a template uses cannot be unlinked; the server enforces it (409).
const router = useRouter();
const repos = ref<ImageRepo[]>([]);
const loading = ref(false);
const error = ref<unknown>(null);
const notice = ref('');

const selected = ref<ImageRepo | null>(null);
const dialogOpen = ref(false);
const linked = ref<ImageRepo | null>(null);
const toUnlink = ref<ImageRepo | null>(null);
const unlinkError = ref<unknown>(null);

const headers = [
  { title: 'Name', key: 'name' },
  { title: 'Repository', key: 'url', sortable: false },
  { title: 'Branch', key: 'branch', sortable: false },
  { title: 'Registry', key: 'registry', sortable: false },
  { title: 'Pull credentials', key: 'pullCredentials', sortable: false },
  { title: 'Templates', key: 'templates', sortable: false },
  { title: '', key: 'actions', sortable: false, align: 'end' as const },
];

async function load(): Promise<void> {
  loading.value = true;
  error.value = null;
  try {
    repos.value = await imagesApi.listRepos();
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
}
onMounted(load);

function edit(r: ImageRepo | null): void {
  selected.value = r;
  dialogOpen.value = true;
}

function saved(r: ImageRepo): void {
  const i = repos.value.findIndex((x) => x.name === r.name);
  if (i >= 0) {
    repos.value[i] = r;
    notice.value = `Saved ${r.name}.`;
  } else {
    repos.value = [...repos.value, r].sort((a, b) => a.name.localeCompare(b.name));
    linked.value = r;
  }
}

function open(r: ImageRepo): void {
  void router.push({ name: 'image-repo', params: { repo: r.name } });
}

async function unlink(): Promise<void> {
  if (!toUnlink.value) return;
  unlinkError.value = null;
  try {
    await imagesApi.unlink(toUnlink.value.name);
    repos.value = repos.value.filter((r) => r.name !== toUnlink.value?.name);
    notice.value = `Unlinked ${toUnlink.value.name}.`;
    toUnlink.value = null;
  } catch (e) {
    unlinkError.value = e;
  }
}

const actionText: Record<BootstrapResult['action'], string> = {
  created: 'committed',
  updated: 'updated',
  unchanged: 'already up to date',
};
</script>

<template>
  <PageHeader title="Images">
    <v-btn
      :icon="mdiRefresh"
      variant="text"
      aria-label="Reload the image repositories"
      @click="load"
    />
    <v-btn color="primary" :prepend-icon="mdiPlus" data-testid="link-repo" @click="edit(null)">
      Link repository
    </v-btn>
  </PageHeader>
  <p class="text-body-medium text-medium-emphasis mb-4">
    Workspace images live in Git repositories whose CI builds them. Link a GitHub or Gitea
    repository, then compose its images from the base image and Dev Container Features.
  </p>

  <ErrorAlert :error="error" class="mb-4" />

  <v-alert
    v-if="linked"
    type="success"
    variant="tonal"
    closable
    class="mb-4"
    data-testid="linked"
    @click:close="linked = null"
  >
    <div>Linked {{ linked.name }}.</div>
    <div v-for="b in linked.bootstrap ?? []" :key="b.path" class="text-body-medium">
      <code>{{ b.path }}</code> {{ actionText[b.action] }}
      <a v-if="b.url" :href="b.url" target="_blank" rel="noopener">(commit)</a>
    </div>
  </v-alert>

  <v-data-table
    :headers="headers"
    :items="repos"
    :loading="loading"
    item-value="name"
    density="comfortable"
    hover
    no-data-text="No repository linked yet."
    data-testid="repos-table"
    @click:row="(_: unknown, row: { item: ImageRepo }) => open(row.item)"
  >
    <template #[`item.name`]="{ item }">
      <span class="font-weight-medium" :data-testid="`repo-${item.name}`">{{ item.name }}</span>
    </template>
    <template #[`item.url`]="{ item }">
      <a :href="item.url" target="_blank" rel="noopener" @click.stop>{{ item.url }}</a>
    </template>
    <template #[`item.registry`]="{ item }">
      <code>{{ item.registry }}</code>
    </template>
    <template #[`item.pullCredentials`]="{ item }">
      {{ item.pullCredentials ? 'Set' : 'None' }}
    </template>
    <template #[`item.templates`]="{ item }">
      {{ item.templates.length ? item.templates.join(', ') : '–' }}
    </template>
    <template #[`item.actions`]="{ item }">
      <v-menu>
        <template #activator="{ props }">
          <v-btn
            v-bind="props"
            :icon="mdiDotsVertical"
            variant="text"
            size="small"
            :aria-label="`Actions for ${item.name}`"
            :data-testid="`actions-${item.name}`"
            @click.stop
          />
        </template>
        <v-list density="compact">
          <v-list-item :prepend-icon="mdiCog" title="Settings" @click="edit(item)" />
          <v-list-item
            :prepend-icon="mdiLinkOff"
            title="Unlink"
            base-color="error"
            :disabled="item.templates.length > 0"
            :subtitle="
              item.templates.length > 0
                ? `Used by the template(s) ${item.templates.join(', ')}`
                : undefined
            "
            data-testid="unlink"
            @click="
              toUnlink = item;
              unlinkError = null;
            "
          />
        </v-list>
      </v-menu>
    </template>
  </v-data-table>

  <RepoDialog v-model="dialogOpen" :repo="selected" @saved="saved" />

  <v-dialog
    :model-value="toUnlink !== null"
    max-width="480"
    @update:model-value="(v: boolean) => !v && (toUnlink = null)"
  >
    <v-card v-if="toUnlink" :title="`Unlink ${toUnlink.name}?`">
      <v-card-text>
        <p>
          The platform forgets the repository and deletes its stored tokens. The Git repository, its
          workflow and the built images stay untouched.
        </p>
        <ErrorAlert :error="unlinkError" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="toUnlink = null">Cancel</v-btn>
        <v-btn color="error" data-testid="confirm-unlink" @click="unlink">Unlink</v-btn>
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
