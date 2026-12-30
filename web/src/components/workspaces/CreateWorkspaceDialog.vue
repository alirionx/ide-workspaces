<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, ref, useTemplateRef, watch } from 'vue';
import type { Backup } from '../../api/backups';
import { ApiError } from '../../api/client';
import { limitsApi, type LimitsInfo } from '../../api/limits';
import { usersApi } from '../../api/users';
import { useAuthStore } from '../../stores/auth';
import {
  workspacesApiFor,
  type Preview,
  type Resources,
  type Template,
  type Workspace,
} from '../../api/workspaces';
import { useWorkspacesStore } from '../../stores/workspaces';
import { backupTime, formatSize, formatTime, restoreStorage } from '../backups/backups';
import ErrorAlert from '../ErrorAlert.vue';
import LimitsHint from '../limits/LimitsHint.vue';
import { parseQuantity, podAmounts, shortages, type Amounts } from '../limits/limits';
import IdleField from './IdleField.vue';
import ResourceFields from './ResourceFields.vue';
import { dotfilesPlaceholder, dotfilesRule, gitRepoPlaceholder, gitRepoRule } from './repoUrl';

const CodeView = defineAsyncComponent(() => import('../CodeView.vue'));

// The create wizard (FP5-F-03): template, then name, resources, Git and dotfiles repository with a
// live check through the server's dry run (host preview, retained volume), then the resulting
// Workspace. Admins may create the workspace for another user (FP8-F-04). The dotfiles repository
// is prefilled with the owner's setting (FP12-F-08); a template with Docker is pointed out
// (FP12-F-06). A restore fills the new home volume from a backup (FP14-F-10). The time without use
// starts with the template's default (FP7-F-13). What is left of the owner's limits, and the one in
// the way, shows before the review (FP9-F-13).
const open = defineModel<boolean>({ required: true });
const props = defineProps<{
  // Reuse the retained volume of this name (FP5-F-09).
  reuse?: string;
  // Create for this user through the admin routes (FP8-F-04, FP8-F-05).
  owner?: string;
  // Let the admin choose the owner among the enabled users (FP8-F-04).
  chooseOwner?: boolean;
  // Restore the home from this backup (FP14-F-10).
  restore?: Backup;
}>();
const emit = defineEmits<{ created: [ws: Workspace] }>();

const store = useWorkspacesStore();
const auth = useAuthStore();

// Wait this long after the last keystroke before asking the server.
const previewDelay = 400;

const step = ref(1);
const chosenOwner = ref<string | null>(null);
const owners = ref<string[]>([]);
// The dotfiles repositories of the users an admin may choose, for the prefill (FP12-F-08).
const ownerDotfiles = ref<Record<string, string>>({});
const template = ref<Template | null>(null);
const name = ref('');
const resources = ref<Resources>({ cpu: '', memory: '', storage: '' });
const gitRepo = ref('');
const dotfilesRepo = ref('');
const idleMinutes = ref(0);
const adoptVolume = ref(false);

const preview = ref<Preview | null>(null);
const previewError = ref<unknown>(null);
const checking = ref(false);
const loadError = ref<unknown>(null);
const busy = ref(false);
const error = ref<unknown>(null);

let timer: ReturnType<typeof setTimeout> | undefined;
let sequence = 0;

const request = computed(() => ({
  name: name.value.trim(),
  template: template.value?.name ?? '',
  cpu: resources.value.cpu,
  memory: resources.value.memory,
  storage: resources.value.storage,
  gitRepo: gitRepo.value.trim(),
  dotfilesRepo: dotfilesRepo.value.trim(),
  idleTimeoutMinutes: idleMinutes.value,
  adoptVolume: adoptVolume.value,
  ...(props.restore ? { restoreFrom: props.restore.name } : {}),
}));

const api = computed(() => workspacesApiFor(chosenOwner.value ?? undefined));
// Deprecated templates are not offered (FP8-F-09).
const offered = computed(() => store.templates.filter((t) => !t.deprecated));
const ownerMissing = computed(() => !!props.chooseOwner && !chosenOwner.value);

// The limits of the owner; null while loading, and the dialog works without them.
const limits = ref<LimitsInfo | null>(null);
const otherOwner = computed(() =>
  chosenOwner.value && chosenOwner.value !== auth.me?.username ? chosenOwner.value : undefined,
);
const need = computed((): Partial<Amounts> => {
  if (!template.value) return { workspaces: 1 };
  return {
    workspaces: 1,
    ...podAmounts(resources.value, template.value.docker),
    // A reused volume counts already; the server knows its size.
    storage: adoptVolume.value ? 0 : (parseQuantity(resources.value.storage) ?? 0),
  };
});
// The hint above says the same as the server.
const shownPreviewError = computed(() => {
  const e = previewError.value;
  const same = e instanceof ApiError && e.code === 'limit_exceeded' && limits.value;
  return same && shortages(same, need.value).length > 0 ? null : e;
});

watch([open, chosenOwner], async () => {
  limits.value = null;
  if (!open.value || ownerMissing.value) return;
  const owner = chosenOwner.value;
  try {
    const info = await limitsApi.get(owner ?? undefined);
    if (owner === chosenOwner.value) limits.value = info;
  } catch {
    // The server checks the limits in the preview.
  }
});

const canContinue = computed(
  () =>
    preview.value !== null &&
    !checking.value &&
    previewError.value === null &&
    !(props.restore && preview.value.retainedVolume),
);

watch(open, async (value) => {
  if (!value) return;
  step.value = 1;
  chosenOwner.value = props.owner ?? null;
  template.value = null;
  name.value = props.reuse ?? suggestedName(props.restore);
  gitRepo.value = '';
  // A restored home brings the dotfiles it had.
  dotfilesRepo.value = props.owner || props.restore ? '' : (auth.me?.dotfilesRepo ?? '');
  adoptVolume.value = !!props.reuse;
  preview.value = previewError.value = error.value = loadError.value = null;
  try {
    await store.loadTemplates();
    if (props.chooseOwner) {
      const users = (await usersApi.list()).filter((u) => !u.disabled && u.namespaceReady);
      owners.value = users.map((u) => u.username);
      ownerDotfiles.value = Object.fromEntries(
        users.map((u) => [u.username, u.dotfilesRepo ?? '']),
      );
    } else if (props.owner) {
      dotfilesRepo.value = (await usersApi.get(props.owner)).dotfilesRepo ?? '';
    }
  } catch (e) {
    loadError.value = e;
  }
});

// An admin choosing the owner gets that user's dotfiles repository (FP12-F-08).
watch(chosenOwner, (owner) => {
  if (props.chooseOwner && owner) dotfilesRepo.value = ownerDotfiles.value[owner] ?? '';
});

// The name of the lost workspace, or a variant of it while that one still exists.
function suggestedName(b?: Backup): string {
  if (!b) return '';
  return b.workspaceExists
    ? `${b.workspace.slice(0, 27).replace(/-+$/, '')}-restored`
    : b.workspace;
}

// Focus the name once here instead of Vuetify's autofocus, which focuses again shortly after the
// field appears: what somebody types into another field by then would end up in the name.
const nameField = useTemplateRef<{ focus: () => void }>('nameField');
watch(step, async (value) => {
  if (value !== 2) return;
  await nextTick();
  nameField.value?.focus();
});

function choose(t: Template): void {
  template.value = t;
  resources.value = { ...t.defaults };
  idleMinutes.value = t.idleTimeout?.defaultMinutes ?? 0;
  if (props.restore) {
    resources.value.storage = restoreStorage(props.restore.size, t.defaults.storage);
  }
  step.value = 2;
}

watch(request, () => {
  if (step.value < 2) return;
  clearTimeout(timer);
  preview.value = null;
  previewError.value = null;
  if (!request.value.name) return;
  checking.value = true;
  timer = setTimeout(() => void check(), previewDelay);
});

async function check(): Promise<void> {
  const mine = ++sequence;
  checking.value = true;
  try {
    const result = await api.value.preview(request.value);
    if (mine === sequence) preview.value = result;
  } catch (e) {
    if (mine === sequence) previewError.value = e;
  } finally {
    if (mine === sequence) checking.value = false;
  }
}

async function create(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    const ws = await api.value.create(request.value);
    emit('created', ws);
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}

function formatDate(value?: string): string {
  return value ? new Date(value).toLocaleDateString() : 'an unknown date';
}
</script>

<template>
  <v-dialog v-model="open" max-width="760" scrollable>
    <v-card
      :title="restore ? 'New workspace from a backup' : 'New workspace'"
      data-testid="create-dialog"
    >
      <v-card-text>
        <ErrorAlert :error="loadError" class="mb-3" />
        <v-alert
          v-if="restore && step < 3"
          type="info"
          variant="tonal"
          density="compact"
          class="mb-4"
          data-testid="restore-source"
        >
          The home is restored from the backup of <strong>{{ restore.workspace }}</strong> from
          {{ formatTime(backupTime(restore)) }} ({{ formatSize(restore.size) }}) before the
          workspace starts. Docker images, containers and volumes are not part of it.
        </v-alert>

        <template v-if="step === 1">
          <v-autocomplete
            v-if="chooseOwner"
            v-model="chosenOwner"
            :items="owners"
            label="Owner"
            hint="The user the workspace is created for; only enabled users whose namespace is ready. No default."
            persistent-hint
            class="mb-4"
            data-testid="field-owner"
          />
          <LimitsHint :info="limits" :need="need" :owner="otherOwner" class="mb-4" />
          <p class="text-body-medium mb-3">Choose a template: it sets the image and the limits.</p>
          <v-list lines="three" density="comfortable" data-testid="template-list">
            <v-list-item
              v-for="t in offered"
              :key="t.name"
              :title="t.displayName"
              :subtitle="t.description || t.image"
              :disabled="ownerMissing"
              border
              rounded
              class="mb-2"
              @click="choose(t)"
            >
              <template #append>
                <v-chip
                  v-if="t.docker"
                  size="x-small"
                  label
                  color="info"
                  variant="tonal"
                  class="mr-2"
                  data-testid="template-docker"
                >
                  Docker
                </v-chip>
                <span class="text-body-small text-medium-emphasis">
                  up to {{ t.limits.cpu }} CPU · {{ t.limits.memory }} · {{ t.limits.storage }}
                </span>
              </template>
            </v-list-item>
          </v-list>
          <v-alert v-if="offered.length === 0 && !loadError" type="info" variant="tonal">
            There are no templates yet; ask an admin to add one.
          </v-alert>
        </template>

        <template v-else-if="step === 2 && template">
          <p class="text-body-medium mb-4">
            <template v-if="chosenOwner && chosenOwner !== props.owner"
              >For <strong>{{ chosenOwner }}</strong> ·
            </template>
            Template <strong>{{ template.displayName }}</strong>
            <v-btn variant="text" size="small" @click="step = 1">Change</v-btn>
          </p>
          <v-alert
            v-if="template.docker"
            type="info"
            variant="tonal"
            density="compact"
            class="mb-4"
            data-testid="docker-hint"
          >
            This template includes Docker: <code>docker</code> and <code>docker compose</code> work
            in the terminal. The Docker daemon gets {{ template.docker.cpu }} CPU and
            {{ template.docker.memory }} memory in addition to the resources below; images and
            volumes are stored in the home volume and count against its size.
          </v-alert>
          <v-text-field
            ref="nameField"
            v-model="name"
            label="Name"
            hint="1–36 lowercase letters, digits or dashes; part of the URL and cannot be changed later. No default."
            persistent-hint
            autocomplete="off"
            :loading="checking"
            class="mb-3"
            data-testid="field-name"
          />
          <div v-if="preview" class="text-body-medium mb-4" data-testid="host-preview">
            Address: <code>{{ preview.workspace.url }}</code>
          </div>
          <v-alert
            v-if="preview?.retainedVolume"
            type="info"
            variant="tonal"
            class="mb-4"
            data-testid="retained-volume"
          >
            The home volume of an earlier workspace <strong>{{ name }}</strong> was kept ({{
              preview.retainedVolume.size
            }}, deleted on {{ formatDate(preview.retainedVolume.retainedAt) }}).
            <template v-if="restore">
              A backup is restored into a new volume only: choose another name, or delete that
              volume under Workspaces first.
            </template>
            <v-checkbox
              v-else
              v-model="adoptVolume"
              label="Reuse it with all its files"
              hint="Otherwise delete it under retained volumes first. Default: reuse when you came from there."
              persistent-hint
              density="compact"
            />
          </v-alert>
          <ResourceFields
            v-model="resources"
            :defaults="template.defaults"
            :limits="template.limits"
            class="mb-3"
          />
          <LimitsHint :info="limits" :need="need" :owner="otherOwner" class="mb-4" />
          <IdleField v-model="idleMinutes" :template="template.idleTimeout" class="mb-3" />
          <v-text-field
            v-model="gitRepo"
            label="Git repository"
            :rules="[gitRepoRule]"
            :placeholder="gitRepoPlaceholder"
            hint="https:// repository, cloned into ~/project on the first start while that folder is empty; a private one needs Git credentials for its host on the Account page. Default: none."
            persistent-hint
            class="mb-3"
          />
          <v-text-field
            v-model="dotfilesRepo"
            label="Dotfiles repository"
            :rules="[dotfilesRule]"
            :placeholder="dotfilesPlaceholder"
            hint="https:// repository with your shell and tool settings, applied once at the first start: its install script runs, or its dotfiles are linked into your home. A private one needs Git credentials for its host on the Account page. Default: the setting of your account."
            persistent-hint
            class="mb-3"
            data-testid="field-dotfiles"
          />
          <ErrorAlert :error="shownPreviewError" data-testid="preview-error" />
        </template>

        <template v-else-if="step === 3 && preview">
          <p class="text-body-medium mb-3">
            This Workspace resource will be created; the workspace starts right away at
            <code>{{ preview.workspace.url }}</code>.
          </p>
          <CodeView :value="preview.after" height="320px" />
          <ErrorAlert :error="error" class="mt-3" />
        </template>
      </v-card-text>

      <v-card-actions>
        <v-btn v-if="step > 1" variant="text" @click="step--">Back</v-btn>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          v-if="step === 2"
          color="primary"
          :disabled="!canContinue"
          data-testid="next"
          @click="step = 3"
        >
          Review
        </v-btn>
        <v-btn
          v-if="step === 3"
          color="primary"
          :loading="busy"
          data-testid="create"
          @click="create"
        >
          Create
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
