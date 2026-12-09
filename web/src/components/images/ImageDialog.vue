<script setup lang="ts">
import { mdiDelete, mdiPlus } from '@mdi/js';
import { computed, defineAsyncComponent, ref, watch } from 'vue';
import { imagesApi, type Image, type ImageRequest } from '../../api/images';
import ErrorAlert from '../ErrorAlert.vue';
import {
  compareVersions,
  fromRows,
  imageNameRule,
  nextVersion,
  optionsError,
  toRows,
  versionRule,
  type FeatureRow,
} from './images';

// Monaco loads only when a preview is shown.
const CodeView = defineAsyncComponent(() => import('../CodeView.vue'));

// Creates an image or changes one (FP11-F-04): the form, then a preview of devcontainer.json
// (for a change, a diff against the committed file, NF-09), then one commit. A change must raise
// the version and starts from the blob SHA read here; the server refuses anything else.
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ repo: string; image: string | null; defaultBaseImage: string }>();
const emit = defineEmits<{ saved: [image: Image] }>();

const name = ref('');
const description = ref('');
const version = ref('');
const baseImage = ref('');
const rows = ref<FeatureRow[]>([]);
const current = ref<Image | null>(null);
const preview = ref<Image | null>(null);
const loading = ref(false);
const busy = ref(false);
const error = ref<unknown>(null);

const editing = computed(() => props.image !== null);
const versionHint = computed(() =>
  current.value
    ? `Must be higher than ${current.value.version}: a version is built once, so its tag never changes. Default: the next patch version.`
    : 'X.Y.Z, the tag of the built image. Default: 1.0.0.',
);
const versionRules = [
  versionRule,
  (v: string) =>
    !current.value ||
    compareVersions(v, current.value.version) > 0 ||
    `Raise the version above ${current.value.version}.`,
];
const valid = computed(
  () =>
    (editing.value || imageNameRule(name.value) === true) &&
    versionRules.every((r) => r(version.value) === true) &&
    rows.value.every((r) => optionsError(r.options) === ''),
);

watch(open, async (value) => {
  if (!value) return;
  error.value = null;
  preview.value = null;
  current.value = null;
  name.value = props.image ?? '';
  description.value = '';
  version.value = '1.0.0';
  baseImage.value = props.defaultBaseImage;
  rows.value = [];
  if (!props.image) return;
  loading.value = true;
  try {
    const img = await imagesApi.get(props.repo, props.image);
    current.value = img;
    description.value = img.description;
    version.value = nextVersion(img.version);
    baseImage.value = img.image;
    rows.value = toRows(img.features);
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
});

function request(dryRun: boolean): ImageRequest {
  return {
    name: editing.value ? undefined : name.value.trim(),
    image: baseImage.value.trim(),
    features: fromRows(rows.value),
    version: version.value.trim(),
    description: description.value.trim(),
    sha: current.value?.sha,
    dryRun,
  };
}

async function send(dryRun: boolean): Promise<Image> {
  return props.image
    ? imagesApi.save(props.repo, props.image, request(dryRun))
    : imagesApi.create(props.repo, request(dryRun));
}

async function showPreview(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    preview.value = await send(true);
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}

async function commit(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    emit('saved', await send(false));
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="900" scrollable>
    <v-card
      :title="editing ? `Edit ${image}` : 'New image'"
      :subtitle="preview ? 'Preview of devcontainer.json' : undefined"
      data-testid="image-dialog"
    >
      <v-card-text>
        <v-progress-linear v-if="loading" indeterminate class="mb-3" />
        <template v-if="!preview">
          <v-text-field
            v-if="!editing"
            v-model="name"
            label="Name"
            :rules="[imageNameRule]"
            hint="The image's name in the registry, e.g. python; lowercase letters or digits, separated by dots, dashes or underscores. It cannot be changed later. No default."
            persistent-hint
            autofocus
            class="mb-3"
            data-testid="field-image-name"
          />
          <v-text-field
            v-model="description"
            label="Description"
            hint="What the image contains, e.g. Python 3.13 with uv. Default: none."
            persistent-hint
            class="mb-3"
            data-testid="field-description"
          />
          <v-text-field
            v-model="version"
            label="Version"
            :rules="versionRules"
            :hint="versionHint"
            persistent-hint
            class="mb-3"
            data-testid="field-version"
          />
          <v-text-field
            v-model="baseImage"
            label="Base image"
            :hint="`The image the Features are installed on; it must build on ide-workspaces-devbox-base, which runs code-server. Default: ${defaultBaseImage}.`"
            persistent-hint
            class="mb-4"
            data-testid="field-base-image"
          />

          <div class="d-flex align-center mb-1">
            <div class="text-subtitle-2">Dev Container Features</div>
            <v-spacer />
            <v-btn
              variant="text"
              size="small"
              :prepend-icon="mdiPlus"
              data-testid="add-feature"
              @click="rows.push({ id: '', options: '' })"
            >
              Add
            </v-btn>
          </div>
          <p class="text-caption text-medium-emphasis mb-2">
            E.g. ghcr.io/devcontainers/features/node:1 with options {"version": "22"}; see
            containers.dev/features. The Dev Containers CLI orders them by their dependencies.
            Default: none. Rows without an ID are dropped.
          </p>
          <div
            v-for="(f, i) in rows"
            :key="i"
            class="d-flex flex-wrap ga-2 align-start mb-2"
            :data-testid="`feature-${i}`"
          >
            <v-text-field
              v-model="f.id"
              label="Feature ID"
              density="compact"
              hide-details
              class="feature-id"
              :data-testid="`feature-id-${i}`"
            />
            <v-text-field
              v-model="f.options"
              label="Options (JSON)"
              density="compact"
              :error-messages="optionsError(f.options)"
              :hide-details="optionsError(f.options) === ''"
              class="feature-options"
              :data-testid="`feature-options-${i}`"
            />
            <v-btn
              :icon="mdiDelete"
              variant="text"
              size="small"
              :aria-label="`Remove ${f.id || 'the Feature'}`"
              @click="rows.splice(i, 1)"
            />
          </div>
        </template>

        <template v-else>
          <p class="text-body-2 mb-2">
            <code>{{ preview.path }}</code> is committed to the repository; its CI then builds
            <code>{{ preview.reference }}:{{ preview.version }}</code
            >.
          </p>
          <CodeView
            :value="preview.content"
            :original="preview.previous"
            height="380px"
            data-testid="image-preview"
          />
        </template>
        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>

      <v-card-actions>
        <v-btn v-if="preview" variant="text" data-testid="back" @click="preview = null">
          Back
        </v-btn>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          v-if="!preview"
          color="primary"
          :loading="busy"
          :disabled="!valid || loading"
          data-testid="preview-image"
          @click="showPreview"
        >
          Preview
        </v-btn>
        <v-btn v-else color="primary" :loading="busy" data-testid="commit-image" @click="commit">
          Commit and build
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.feature-id {
  flex: 2 1 320px;
}
.feature-options {
  flex: 1 1 220px;
}
</style>
