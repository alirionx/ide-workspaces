<script setup lang="ts">
import { mdiDelete, mdiPlus } from '@mdi/js';
import { computed, nextTick, ref, watch } from 'vue';
import { imagesApi, type ImageRepo } from '../../api/images';
import { templatesApi, type AdminTemplate, type EnvVar } from '../../api/templates';
import type { Resources } from '../../api/workspaces';
import ErrorAlert from '../ErrorAlert.vue';
import { idleMinutesRule } from '../workspaces/idle';
import { imageChoices, linkWarning, suggestRepo, type ImageChoice } from './imagerepo';

// Creates a template, or edits one created in the UI (FP8-F-07). The server validates every field
// and answers with a readable message (422); templates of the chart never reach this dialog
// (FP8-F-08). Docker is enabled per template with the sidecar's fixed resources (FP12-F-01). The
// link to an image repository gives workspaces its pull credentials; it is prefilled when the image
// is in the registry of exactly one linked repository (FP11-F-07). The images of a chosen repository
// are offered in a menu and pinned by their digest (FP11-F-06). The idle timeout stops unused
// workspaces (FP7-F-13).
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ template: AdminTemplate | null }>();
const emit = defineEmits<{ saved: [t: AdminTemplate] }>();

const namePattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
const empty = (): Resources => ({ cpu: '', memory: '', storage: '' });

const name = ref('');
const displayName = ref('');
const description = ref('');
const image = ref('');
const defaults = ref<Resources>(empty());
const limits = ref<Resources>(empty());
const env = ref<EnvVar[]>([]);
const deprecated = ref(false);
const docker = ref(false);
const dockerCPU = ref('');
const dockerMemory = ref('');
const idleDefault = ref('');
const idleMax = ref('');
const imageRepository = ref<string | null>('');
const repos = ref<ImageRepo[]>([]);
const choices = ref<ImageChoice[]>([]);
const loadingImages = ref(false);
const pinning = ref(false);
const imageError = ref('');
const listNote = ref('');
const menu = ref(false);
let seq = 0;
const busy = ref(false);
const error = ref<unknown>(null);

const editing = computed(() => props.template !== null);
const nameRule = (v: string) =>
  namePattern.test(v) ||
  '1–63 lowercase letters, digits or dashes, not starting or ending with a dash.';
const valid = computed(
  () =>
    (editing.value || nameRule(name.value) === true) &&
    displayName.value.trim() !== '' &&
    image.value.trim() !== '' &&
    !pinning.value &&
    (!docker.value || (dockerCPU.value.trim() !== '' && dockerMemory.value.trim() !== '')) &&
    idleMinutesRule(idleDefault.value) === true &&
    idleMinutesRule(idleMax.value) === true &&
    idleMaxRule(idleMax.value) === true,
);
// The server checks the same: a maximum needs a default, which must not exceed it (FP7-F-01).
function idleMaxRule(max: string): true | string {
  if (max.trim() === '') return true;
  if (idleDefault.value.trim() === '') return 'Enter the default as well.';
  return Number(max) >= Number(idleDefault.value) || 'It must not be below the default.';
}
const repoWarning = computed(() =>
  linkWarning(image.value, imageRepository.value ?? '', repos.value),
);

// suggest fills an empty link from the image when the dialog opens or the image changes; a chosen
// link stays.
function suggest(): void {
  if (!imageRepository.value) imageRepository.value = suggestRepo(image.value, repos.value);
}

watch(image, suggest);

const imageHint = computed(() => {
  const about =
    'It must build on ide-workspaces-devbox-base. New workspaces copy it; workspaces using the template are offered the update. No default.';
  return choices.value.length
    ? `Choose an image of the repository, its current version is then pinned by its digest, or enter another one. ${about}`
    : `${listNote.value}Workspace image, ideally with a digest (ghcr.io/org/devbox-python:1.2.0@sha256:…). ${about}`;
});

// The combobox emits an item of the menu as an object, entered text as a string and null when it is
// cleared.
function setImage(value: string | ImageChoice | null): void {
  seq++;
  pinning.value = false;
  imageError.value = '';
  if (value !== null && typeof value === 'object') void pin(value);
  else image.value = value ?? '';
}

// pin fills in the reference of a chosen image with its digest; a version that is not in the
// registry, e.g. after a failed build, cannot be used.
async function pin(choice: ImageChoice): Promise<void> {
  const mine = seq;
  pinning.value = true;
  image.value = choice.value;
  try {
    const d = await imagesApi.digest(imageRepository.value ?? '', choice.name, choice.version);
    if (mine === seq) image.value = d.image;
  } catch (e) {
    if (mine !== seq) return;
    image.value = '';
    imageError.value = `${choice.title} cannot be used: ${(e as Error).message}`;
  } finally {
    await nextTick(); // the menu stays closed, see setMenu
    if (mine === seq) pinning.value = false;
  }
}

watch(open, (value) => {
  if (!value) return;
  const t = props.template;
  name.value = t?.name ?? '';
  displayName.value = t?.displayName ?? '';
  description.value = t?.description ?? '';
  image.value = t?.image ?? '';
  defaults.value = t ? { ...t.defaults } : { cpu: '1', memory: '2Gi', storage: '10Gi' };
  limits.value = t ? { ...t.limits } : { cpu: '4', memory: '8Gi', storage: '50Gi' };
  env.value = t ? t.env.map((e) => ({ ...e })) : [];
  deprecated.value = t?.deprecated ?? false;
  docker.value = !!t?.docker;
  dockerCPU.value = t?.docker?.cpu ?? '2';
  dockerMemory.value = t?.docker?.memory ?? '4Gi';
  idleDefault.value = String(t?.idleTimeout?.defaultMinutes ?? '');
  idleMax.value = String(t?.idleTimeout?.maxMinutes ?? '');
  imageRepository.value = t?.imageRepository ?? '';
  seq++;
  pinning.value = false;
  menu.value = false;
  imageError.value = '';
  error.value = null;
  void loadRepos();
});

// The images of the chosen repository for the menu; without them the image is entered by hand.
watch([open, imageRepository], async () => {
  choices.value = [];
  listNote.value = '';
  loadingImages.value = false;
  if (open.value && imageRepository.value) await loadImages(imageRepository.value);
});

async function loadImages(repo: string): Promise<void> {
  loadingImages.value = true;
  if (!choices.value.length) listNote.value = `Loading the images of ${repo} … `;
  try {
    const list = imageChoices(await imagesApi.list(repo));
    if (imageRepository.value !== repo) return;
    choices.value = list;
    listNote.value = list.length ? '' : `${repo} has no images yet. `;
  } catch (e) {
    if (imageRepository.value !== repo) return;
    listNote.value = `The images of ${repo} could not be loaded (${(e as Error).message}); enter the image by hand. `;
  }
  loadingImages.value = false;
}

// The combobox opens its menu whenever the text of the focused field changes, also when pin fills
// in the reference; that must not cover the result. Opened by hand while an image is being built,
// the menu reads the build states again.
function setMenu(value: boolean): void {
  if (value && pinning.value) return;
  menu.value = value;
  const repo = imageRepository.value;
  if (value && repo && !loadingImages.value && choices.value.some((c) => c.building)) {
    void loadImages(repo);
  }
}

// loadRepos reads the linked image repositories for the link; without them the field stays empty.
async function loadRepos(): Promise<void> {
  try {
    repos.value = await imagesApi.listRepos();
  } catch {
    repos.value = [];
  }
  suggest();
}

const resourceFields = [
  { key: 'cpu', label: 'CPU', example: 'cores, e.g. 2 or 500m' },
  { key: 'memory', label: 'Memory', example: 'e.g. 4Gi' },
  { key: 'storage', label: 'Storage', example: 'home volume, e.g. 20Gi' },
] as const;

async function save(): Promise<void> {
  busy.value = true;
  error.value = null;
  const body = {
    displayName: displayName.value,
    description: description.value,
    image: image.value.trim(),
    defaults: defaults.value,
    limits: limits.value,
    env: env.value.filter((e) => e.name.trim() !== ''),
    deprecated: deprecated.value,
    docker: docker.value ? { cpu: dockerCPU.value, memory: dockerMemory.value } : null,
    imageRepository: imageRepository.value ?? '',
    idleTimeout: idleDefault.value.trim()
      ? {
          defaultMinutes: Number(idleDefault.value),
          ...(idleMax.value.trim() ? { maxMinutes: Number(idleMax.value) } : {}),
        }
      : null,
  };
  try {
    const saved = props.template
      ? await templatesApi.update(props.template.name, body)
      : await templatesApi.create({ name: name.value.trim(), ...body });
    emit('saved', saved);
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="760" scrollable>
    <v-card
      :title="editing ? `Edit ${template?.name}` : 'New template'"
      data-testid="template-dialog"
    >
      <v-card-text>
        <v-text-field
          v-if="!editing"
          v-model="name"
          label="Name"
          :rules="[nameRule]"
          hint="1–63 lowercase letters, digits or dashes; workspaces refer to it, it cannot be changed later. No default."
          persistent-hint
          autofocus
          class="mb-3"
          data-testid="field-template-name"
        />
        <v-text-field
          v-model="displayName"
          label="Display name"
          hint="Shown to users in the create wizard, e.g. Python. No default."
          persistent-hint
          class="mb-3"
          data-testid="field-display-name"
        />
        <v-textarea
          v-model="description"
          label="Description"
          hint="What the image contains, e.g. Python 3.13, uv and Node. Default: none."
          persistent-hint
          rows="2"
          auto-grow
          class="mb-3"
        />
        <v-select
          v-model="imageRepository"
          :items="repos"
          item-title="name"
          item-value="name"
          label="Image repository (optional)"
          clearable
          hint="A linked repository of the Images page: its images are offered below, and workspaces get its pull credentials, which a private image needs. Prefilled when the image is in the registry of exactly one repository. Default: none."
          persistent-hint
          class="mb-3"
          data-testid="field-image-repository"
        />
        <v-combobox
          :model-value="image || null"
          :items="choices"
          label="Image"
          :loading="loadingImages || pinning"
          :menu-icon="choices.length ? '$dropdown' : ''"
          :error-messages="imageError"
          :hint="imageHint"
          persistent-hint
          class="mb-3"
          data-testid="field-image"
          :menu="menu"
          @update:menu="setMenu"
          @update:model-value="setImage"
        >
          <template #item="{ props: item, item: choice }">
            <v-list-item
              v-bind="item"
              :title="choice.title"
              :subtitle="choice.subtitle"
              :data-testid="`image-choice-${choice.name}`"
            />
          </template>
        </v-combobox>
        <v-alert
          v-if="repoWarning"
          type="warning"
          variant="tonal"
          density="compact"
          class="mb-4"
          data-testid="image-repository-warning"
        >
          {{ repoWarning }}
        </v-alert>

        <div class="text-title-small mb-2">Defaults and limits</div>
        <div v-for="f in resourceFields" :key="f.key" class="d-flex flex-wrap ga-3 mb-2">
          <v-text-field
            v-model="defaults[f.key]"
            :label="`${f.label} default`"
            :hint="`What a new workspace starts with, ${f.example}; at most the limit.`"
            persistent-hint
            class="resource-field"
            :data-testid="`field-default-${f.key}`"
          />
          <v-text-field
            v-model="limits[f.key]"
            :label="`${f.label} limit`"
            :hint="`The most a user may choose, ${f.example}. Lowering it does not touch running workspaces.`"
            persistent-hint
            class="resource-field"
            :data-testid="`field-limit-${f.key}`"
          />
        </div>

        <div class="text-title-small mt-4 mb-2">Stop when unused</div>
        <div class="d-flex flex-wrap ga-3 mb-2">
          <v-text-field
            v-model="idleDefault"
            label="Default in minutes"
            :rules="[idleMinutesRule]"
            hint="New workspaces stop after this time without an open browser tab, e.g. 60; users may change it. Existing workspaces keep their setting. Default: empty, workspaces stop only if their users choose a time."
            persistent-hint
            class="resource-field"
            data-testid="field-idle-default"
          />
          <v-text-field
            v-model="idleMax"
            label="Maximum in minutes"
            :rules="[idleMinutesRule, idleMaxRule]"
            hint="The longest time a user may choose, e.g. 480; with it users cannot switch it off. It applies at once to all workspaces of this template, also running ones. Default: empty, no maximum."
            persistent-hint
            class="resource-field"
            data-testid="field-idle-max"
          />
        </div>

        <div class="d-flex align-center mt-4 mb-1">
          <div class="text-title-small">Environment variables</div>
          <v-spacer />
          <v-btn
            variant="text"
            size="small"
            :prepend-icon="mdiPlus"
            data-testid="add-env"
            @click="env.push({ name: '', value: '' })"
          >
            Add
          </v-btn>
        </div>
        <p class="text-body-small text-medium-emphasis mb-2">
          Set in every workspace of this template, e.g. TZ=Europe/Berlin. Default: none. Rows
          without a name are dropped.
        </p>
        <div v-for="(e, i) in env" :key="i" class="d-flex ga-2 align-center">
          <v-text-field
            v-model="e.name"
            label="Name"
            density="compact"
            hide-details
            :data-testid="`env-name-${i}`"
          />
          <v-text-field
            v-model="e.value"
            label="Value"
            density="compact"
            hide-details
            :data-testid="`env-value-${i}`"
          />
          <v-btn
            :icon="mdiDelete"
            variant="text"
            size="small"
            :aria-label="`Remove ${e.name || 'the variable'}`"
            @click="env.splice(i, 1)"
          />
        </div>

        <v-switch
          v-model="docker"
          label="Docker"
          color="primary"
          hint="Runs a rootless Docker daemon next to each workspace, so users can run docker and docker compose. It needs nodes with Kubernetes 1.36 or later and user namespaces (install guide). Workspaces using the template are offered the change. Default: off."
          persistent-hint
          class="mt-4"
          data-testid="field-docker"
        />
        <div v-if="docker" class="d-flex flex-wrap ga-3 mt-2">
          <v-text-field
            v-model="dockerCPU"
            label="Docker CPU"
            hint="Fixed CPU of the Docker daemon and all its containers, in addition to the workspace's; e.g. 2 or 500m. Default: 2."
            persistent-hint
            class="resource-field"
            data-testid="field-docker-cpu"
          />
          <v-text-field
            v-model="dockerMemory"
            label="Docker memory"
            hint="Fixed memory of the Docker daemon and all its containers, in addition to the workspace's; e.g. 4Gi. Default: 4Gi."
            persistent-hint
            class="resource-field"
            data-testid="field-docker-memory"
          />
        </div>

        <v-checkbox
          v-model="deprecated"
          label="Deprecated"
          hint="Not offered for new workspaces or template switches; workspaces that use it keep running. Default: off."
          persistent-hint
          class="mt-3"
          data-testid="field-deprecated"
        />
        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>

      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          color="primary"
          :loading="busy"
          :disabled="!valid"
          data-testid="save-template"
          @click="save"
        >
          {{ editing ? 'Save' : 'Create' }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.resource-field {
  flex: 1 1 220px;
}
</style>
