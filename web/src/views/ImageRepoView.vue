<script setup lang="ts">
import {
  mdiArrowLeft,
  mdiDelete,
  mdiDotsVertical,
  mdiHistory,
  mdiPencil,
  mdiPin,
  mdiPlus,
  mdiRefresh,
} from '@mdi/js';
import { onBeforeUnmount, onMounted, ref } from 'vue';
import {
  imagesApi,
  type Builds,
  type Image,
  type ImageList,
  type ImageRepo,
  type ImageSummary,
} from '../api/images';
import type { AdminTemplate } from '../api/templates';
import ErrorAlert from '../components/ErrorAlert.vue';
import PageHeader from '../components/PageHeader.vue';
import BuildsDialog from '../components/images/BuildsDialog.vue';
import ImageDialog from '../components/images/ImageDialog.vue';
import UseInTemplateDialog from '../components/images/UseInTemplateDialog.vue';
import { buildColor, buildLabel, buildRunning } from '../components/images/images';
import { BuildPoller } from '../components/images/poller';
import { useAuthStore } from '../stores/auth';

// The images of one repository (FP11-F-04 to FP11-F-06): definitions and builds are read live
// from the provider. The last build of each image refreshes while it runs and after a save.
const props = defineProps<{ repo: string }>();
const auth = useAuthStore();

const repoInfo = ref<ImageRepo | null>(null);
const list = ref<ImageList | null>(null);
const loading = ref(false);
const error = ref<unknown>(null);
const notice = ref('');

const editing = ref<string | null>(null);
const imageDialog = ref(false);
const buildsOf = ref('');
const buildsDialog = ref(false);
const useOf = ref<ImageSummary | null>(null);
const useDialog = ref(false);
const toDelete = ref<ImageSummary | null>(null);
const deleting = ref(false);
const deleteError = ref<unknown>(null);

const headers = [
  { title: 'Image', key: 'name' },
  { title: 'Version', key: 'version', sortable: false },
  { title: 'Features', key: 'features', sortable: false },
  { title: 'Last build', key: 'lastBuild', sortable: false },
  { title: '', key: 'actions', sortable: false, align: 'end' as const },
];

const poller = new BuildPoller((image) => imagesApi.builds(props.repo, image), setBuilds);
onBeforeUnmount(() => poller.stop());

function setBuilds(image: string, builds: Builds): void {
  const item = list.value?.images.find((i) => i.name === image);
  if (item) item.lastBuild = builds.builds[0];
}

async function load(): Promise<void> {
  loading.value = true;
  error.value = null;
  try {
    const [r, l] = await Promise.all([imagesApi.getRepo(props.repo), imagesApi.list(props.repo)]);
    repoInfo.value = r;
    list.value = l;
    for (const i of l.images) poller.track(i.name, buildRunning(i.lastBuild?.state));
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
}
onMounted(load);

function edit(name: string | null): void {
  editing.value = name;
  imageDialog.value = true;
}

function saved(img: Image): void {
  if (!list.value) return;
  const summary: ImageSummary = {
    name: img.name,
    version: img.version,
    description: img.description,
    image: img.image,
    features: img.features.length,
    reference: img.reference,
  };
  const i = list.value.images.findIndex((x) => x.name === img.name);
  if (i >= 0) {
    summary.lastBuild = list.value.images[i]?.lastBuild;
    list.value.images[i] = summary;
  } else {
    list.value.images = [...list.value.images, summary].sort((a, b) =>
      a.name.localeCompare(b.name),
    );
  }
  const updated = img.bootstrap?.length
    ? ` The repository's build files were outdated and updated first: ${img.bootstrap.map((b) => b.path).join(', ')}.`
    : '';
  notice.value = `Committed ${img.name} ${img.version}; the build starts in the repository's CI.${updated}`;
  poller.track(img.name, false, true);
}

function showBuilds(name: string): void {
  buildsOf.value = name;
  buildsDialog.value = true;
}

function useInTemplate(item: ImageSummary): void {
  useOf.value = item;
  useDialog.value = true;
}

function used(t: AdminTemplate): void {
  notice.value = `The template ${t.name} now uses ${t.image}.`;
}

async function remove(): Promise<void> {
  if (!toDelete.value) return;
  deleting.value = true;
  deleteError.value = null;
  const name = toDelete.value.name;
  try {
    // The blob SHA guards against deleting a version changed in Git meanwhile.
    const img = await imagesApi.get(props.repo, name);
    await imagesApi.remove(props.repo, name, img.sha ?? '');
    if (list.value) list.value.images = list.value.images.filter((i) => i.name !== name);
    notice.value = `Deleted ${name}; its built images stay in the registry.`;
    toDelete.value = null;
  } catch (e) {
    deleteError.value = e;
  } finally {
    deleting.value = false;
  }
}
</script>

<template>
  <PageHeader :title="repo">
    <template #prepend>
      <v-btn
        :icon="mdiArrowLeft"
        variant="text"
        :to="{ name: 'image-repos' }"
        aria-label="Back to the image repositories"
      />
    </template>
    <v-btn :icon="mdiRefresh" variant="text" aria-label="Reload the images" @click="load" />
    <v-btn
      color="primary"
      :prepend-icon="mdiPlus"
      :disabled="!list"
      data-testid="new-image"
      @click="edit(null)"
    >
      New image
    </v-btn>
  </PageHeader>

  <div v-if="repoInfo" class="text-body-medium text-medium-emphasis mb-4" data-testid="repo-info">
    <a :href="repoInfo.url" target="_blank" rel="noopener">{{ repoInfo.url }}</a>
    · branch <code>{{ repoInfo.branch }}</code> · images go to <code>{{ repoInfo.registry }}</code>
    <template v-if="repoInfo.pullCredentials"> · pull credentials set</template>
  </div>

  <v-alert
    v-if="repoInfo?.access && !repoInfo.access.ok"
    type="warning"
    variant="tonal"
    class="mb-4"
    data-testid="access-error"
  >
    <div>The repository is not accessible: {{ repoInfo.access.error }}</div>
    <div v-if="repoInfo.access.permission">
      The token lacks the permission {{ repoInfo.access.permission }}.
    </div>
    <div class="text-body-small">
      Rotate the token in the repository's settings on the Images page.
    </div>
  </v-alert>

  <ErrorAlert :error="error" class="mb-4" />

  <v-data-table
    :headers="headers"
    :items="list?.images ?? []"
    :loading="loading"
    item-value="name"
    density="comfortable"
    no-data-text="No images yet. Create one from the base image and Dev Container Features."
    data-testid="images-table"
  >
    <template #[`item.name`]="{ item }">
      <div class="font-weight-medium" :data-testid="`image-${item.name}`">{{ item.name }}</div>
      <div class="text-body-small text-medium-emphasis">
        <code>{{ item.reference }}</code><template v-if="item.description">
          · {{ item.description }}</template
        >
      </div>
      <div v-if="item.error" class="text-body-small text-error">{{ item.error }}</div>
    </template>
    <template #[`item.version`]="{ item }">{{ item.version ?? '–' }}</template>
    <template #[`item.lastBuild`]="{ item }">
      <v-chip
        v-if="item.lastBuild"
        size="small"
        label
        :color="buildColor(item.lastBuild.state)"
        :data-testid="`build-${item.name}`"
        @click="showBuilds(item.name)"
      >
        <v-progress-circular
          v-if="buildRunning(item.lastBuild.state)"
          indeterminate
          size="12"
          width="2"
          class="mr-1"
        />
        {{ buildLabel(item.lastBuild) }}
      </v-chip>
      <span v-else class="text-medium-emphasis">None</span>
    </template>
    <template #[`item.actions`]="{ item }">
      <v-menu>
        <template #activator="{ props: menu }">
          <v-btn
            v-bind="menu"
            :icon="mdiDotsVertical"
            variant="text"
            size="small"
            :aria-label="`Actions for ${item.name}`"
            :data-testid="`actions-${item.name}`"
          />
        </template>
        <v-list density="compact">
          <v-list-item
            :prepend-icon="mdiPencil"
            title="Edit"
            :disabled="!!item.error"
            data-testid="edit-image"
            @click="edit(item.name)"
          />
          <v-list-item
            :prepend-icon="mdiHistory"
            title="Builds"
            data-testid="show-builds"
            @click="showBuilds(item.name)"
          />
          <v-list-item
            v-if="auth.isAdmin"
            :prepend-icon="mdiPin"
            title="Use in template"
            subtitle="Pin a built version by digest"
            :disabled="!item.version"
            data-testid="use-image"
            @click="useInTemplate(item)"
          />
          <v-list-item
            :prepend-icon="mdiDelete"
            title="Delete"
            base-color="error"
            data-testid="delete-image"
            @click="
              toDelete = item;
              deleteError = null;
            "
          />
        </v-list>
      </v-menu>
    </template>
  </v-data-table>

  <ImageDialog
    v-model="imageDialog"
    :repo="repo"
    :image="editing"
    :default-base-image="list?.defaultBaseImage ?? ''"
    @saved="saved"
  />
  <BuildsDialog
    v-model="buildsDialog"
    :repo="repo"
    :image="buildsOf"
    @builds="(image: string, b: Builds) => setBuilds(image, b)"
  />
  <UseInTemplateDialog
    v-if="useOf"
    v-model="useDialog"
    :repo="repo"
    :image="useOf.name"
    :current-version="useOf.version ?? ''"
    @used="used"
  />

  <v-dialog
    :model-value="toDelete !== null"
    max-width="460"
    @update:model-value="(v: boolean) => !v && (toDelete = null)"
  >
    <v-card v-if="toDelete" :title="`Delete the image ${toDelete.name}?`">
      <v-card-text>
        <p>
          Its definition is deleted with a commit. Built images stay in the registry, so templates
          that pin one keep working.
        </p>
        <ErrorAlert :error="deleteError" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="toDelete = null">Cancel</v-btn>
        <v-btn color="error" :loading="deleting" data-testid="confirm-delete-image" @click="remove">
          Delete
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>

  <v-snackbar
    :model-value="notice !== ''"
    :timeout="4000"
    color="success"
    @update:model-value="(v: boolean) => !v && (notice = '')"
  >
    {{ notice }}
  </v-snackbar>
</template>
