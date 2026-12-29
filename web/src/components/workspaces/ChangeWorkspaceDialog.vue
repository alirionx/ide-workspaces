<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from 'vue';
import {
  workspacesApiFor,
  type BackupSchedule,
  type Preview,
  type Resources,
  type UpdateWorkspaceRequest,
  type Workspace,
} from '../../api/workspaces';
import { limitsApi, type LimitsInfo } from '../../api/limits';
import { useWorkspacesStore } from '../../stores/workspaces';
import BackupContents from '../backups/BackupContents.vue';
import ScheduleFields from '../backups/ScheduleFields.vue';
import ErrorAlert from '../ErrorAlert.vue';
import LimitsHint from '../limits/LimitsHint.vue';
import { parseQuantity, podAmounts, type Amounts } from '../limits/limits';
import { idleChoice } from './idle';
import IdleField from './IdleField.vue';
import { dockerLabel, sameDocker } from './phase';
import ResourceFields from './ResourceFields.vue';
import { gitRepoPlaceholder, gitRepoRule } from './repoUrl';

const CodeView = defineAsyncComponent(() => import('../CodeView.vue'));

export type ChangeMode = 'resources' | 'image' | 'template' | 'settings' | 'backup';

// Changes a workspace in two steps: edit, then review the diff of the server's dry run and apply
// (NF-09). Resize (FP5-F-06), update from the template and template switch (FP5-F-05, with the
// template's Docker setting, FP12-F-02), settings (FP5-F-07, the dotfiles read-only, FP12-F-08, the
// time without use, FP7-F-13), backup schedule (FP14-F-07). What is left of the owner's limits shows
// before the review (FP9-F-13).
const open = defineModel<boolean>({ required: true });
// owner: change another user's workspace through the admin routes (FP8-F-03).
const props = defineProps<{ workspace: Workspace | null; mode: ChangeMode; owner?: string }>();
const emit = defineEmits<{ changed: [ws: Workspace] }>();

const store = useWorkspacesStore();

const titles: Record<ChangeMode, string> = {
  resources: 'Change resources',
  image: 'Update from the template',
  template: 'Switch the template',
  settings: 'Settings',
  backup: 'Backup schedule',
};

const resources = ref<Resources>({ cpu: '', memory: '', storage: '' });
const templateName = ref('');
const gitRepo = ref('');
const idleMinutes = ref(0);
const schedule = ref<BackupSchedule>({ frequency: 'off', hour: 3, weekday: 0 });
const storageExpandable = ref(true);

const preview = ref<Preview | null>(null);
const busy = ref(false);
const error = ref<unknown>(null);

const ws = computed(() => props.workspace);
const api = computed(() => workspacesApiFor(props.owner));
const currentTemplate = computed(() =>
  ws.value ? store.templateByName.get(ws.value.template) : undefined,
);
const targetTemplate = computed(() =>
  store.templateByName.get(
    props.mode === 'template' ? templateName.value : (ws.value?.template ?? ''),
  ),
);
// The Docker setting the change brings, when it differs from the workspace's (FP12-F-02).
const dockerChange = computed(() => {
  if (!ws.value || !['image', 'template'].includes(props.mode)) return null;
  const target = targetTemplate.value;
  if (!target || sameDocker(target.docker, ws.value.docker)) return null;
  return { from: ws.value.docker, to: target.docker };
});
// Deprecated templates are not offered for a switch (FP8-F-09).
const otherTemplates = computed(() =>
  store.templates.filter((t) => t.name !== ws.value?.template && !t.deprecated),
);

watch(open, async (value) => {
  if (!value || !ws.value) return;
  preview.value = error.value = null;
  resources.value = { ...ws.value.resources };
  templateName.value = '';
  gitRepo.value = ws.value.gitRepo ?? '';
  idleMinutes.value = ws.value.idleTimeoutMinutes;
  schedule.value = { ...(ws.value.backupSchedule ?? { frequency: 'off', hour: 3, weekday: 0 }) };
  storageExpandable.value = true;
  void loadLimits();
  try {
    await store.loadTemplates();
    idleMinutes.value = idleChoice(ws.value.idleTimeoutMinutes, currentTemplate.value?.idleTimeout);
    if (props.mode === 'resources' || props.mode === 'template') {
      storageExpandable.value = (await api.value.get(ws.value.name)).storageExpandable !== false;
    }
  } catch (e) {
    error.value = e;
  }
});

const body = computed((): UpdateWorkspaceRequest => {
  switch (props.mode) {
    case 'resources':
      return { ...resources.value };
    case 'image':
      return { image: currentTemplate.value?.image ?? '' };
    case 'template':
      return { template: templateName.value, ...resources.value };
    case 'settings':
      return { gitRepo: gitRepo.value.trim(), idleTimeoutMinutes: idleMinutes.value };
    case 'backup':
      return { backupSchedule: schedule.value };
  }
  return {};
});

// Growing the volume, the backup schedule and the time without use need no restart; everything else
// changes the pod.
const restarts = computed(() => {
  if (!ws.value?.running || props.mode === 'backup') return false;
  if (props.mode === 'settings') return gitRepo.value.trim() !== (ws.value.gitRepo ?? '');
  if (props.mode !== 'resources') return true;
  return (
    resources.value.cpu !== ws.value.resources.cpu ||
    resources.value.memory !== ws.value.resources.memory
  );
});

// What the change needs of the owner's limits, and what the workspace has now (FP9-F-13).
const limits = ref<LimitsInfo | null>(null);
const showLimits = computed(() => ['resources', 'image', 'template'].includes(props.mode));
const own = computed((): Partial<Amounts> =>
  ws.value?.running ? podAmounts(ws.value.resources, ws.value.docker) : {},
);
const need = computed((): Partial<Amounts> => {
  if (!ws.value) return {};
  const grown =
    (parseQuantity(resources.value.storage) ?? 0) -
    (parseQuantity(ws.value.resources.storage) ?? 0);
  // A stopped workspace takes CPU and memory only at its next start (FP9-F-10).
  if (!restarts.value) return { storage: grown };
  const docker = props.mode === 'resources' ? ws.value.docker : targetTemplate.value?.docker;
  return { ...podAmounts(resources.value, docker), storage: grown };
});

async function loadLimits(): Promise<void> {
  limits.value = null;
  try {
    limits.value = await limitsApi.get(props.owner);
  } catch {
    // The server checks the limits in the preview.
  }
}

const storageLocked = computed(() =>
  storageExpandable.value
    ? undefined
    : 'The storage class of this home volume does not allow growing it.',
);

async function review(): Promise<void> {
  if (!ws.value) return;
  busy.value = true;
  error.value = null;
  try {
    preview.value = await api.value.previewUpdate(ws.value.name, body.value);
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}

async function apply(): Promise<void> {
  if (!ws.value) return;
  busy.value = true;
  error.value = null;
  try {
    const result = await api.value.update(ws.value.name, body.value);
    emit('changed', result);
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
    <v-card v-if="ws" :title="`${titles[mode]}: ${ws.name}`" data-testid="change-dialog">
      <v-card-text>
        <template v-if="!preview">
          <template v-if="mode === 'resources' && targetTemplate">
            <ResourceFields
              v-model="resources"
              :limits="targetTemplate.limits"
              :min-storage="ws.resources.storage"
              :storage-locked="storageLocked"
            />
          </template>
          <v-alert
            v-else-if="mode === 'resources'"
            type="warning"
            variant="tonal"
            data-testid="template-gone"
          >
            The template {{ ws.template }} no longer exists; switch to another template to change
            the resources.
          </v-alert>

          <template v-if="mode === 'image'">
            <p class="text-body-medium mb-2">The template {{ ws.template }} has changed:</p>
            <p
              v-if="currentTemplate && currentTemplate.image !== ws.image"
              class="text-body-medium"
            >
              Image: <code>{{ ws.image }}</code> → <code>{{ currentTemplate.image }}</code>
            </p>
            <p class="text-body-medium mt-2">Your home directory is kept.</p>
          </template>

          <template v-if="mode === 'template'">
            <v-select
              v-model="templateName"
              label="Template"
              :items="otherTemplates"
              item-title="displayName"
              item-value="name"
              hint="The workspace takes the image of the new template; the home directory is kept. No default."
              persistent-hint
              class="mb-4"
            />
            <ResourceFields
              v-if="targetTemplate"
              v-model="resources"
              :limits="targetTemplate.limits"
              :min-storage="ws.resources.storage"
              :storage-locked="storageLocked"
            />
          </template>

          <v-alert
            v-if="dockerChange"
            type="info"
            variant="tonal"
            density="compact"
            class="mt-4"
            data-testid="docker-change"
          >
            {{ dockerLabel(dockerChange.from) }} → {{ dockerLabel(dockerChange.to) }}.
            <template v-if="!dockerChange.to">
              Docker's images and volumes stay in ~/.local/share/docker and keep using space in your
              home; run <code>docker system prune -a --volumes</code> first if you no longer need
              them.
            </template>
          </v-alert>

          <LimitsHint
            v-if="showLimits"
            :info="limits"
            :need="need"
            :own="own"
            :owner="owner"
            class="mt-4"
          />

          <template v-if="mode === 'backup'">
            <ScheduleFields v-model="schedule" />
            <BackupContents class="mt-4" />
          </template>

          <template v-if="mode === 'settings'">
            <IdleField
              v-model="idleMinutes"
              :template="currentTemplate?.idleTimeout"
              class="mb-3"
            />
            <v-text-field
              v-model="gitRepo"
              label="Git repository"
              :rules="[gitRepoRule]"
              :placeholder="gitRepoPlaceholder"
              hint="https:// repository, cloned into ~/project at the next start, but only while that folder is empty; a private one needs Git credentials for its host on the Account page. Default: none."
              persistent-hint
              class="mb-3"
            />
            <v-text-field
              :model-value="ws.dotfilesRepo || 'none'"
              label="Dotfiles repository"
              hint="Applied once at the first start and therefore read-only; the log is in ~/.dotfiles.log. Change the default for new workspaces under Account."
              persistent-hint
              readonly
              data-testid="field-dotfiles"
            />
          </template>
        </template>

        <template v-else-if="preview">
          <p class="text-body-medium mb-3">Review the change of the Workspace resource:</p>
          <CodeView :value="preview.after" :original="preview.before ?? ''" height="360px" />
          <v-alert
            v-if="restarts"
            type="warning"
            variant="tonal"
            class="mt-3"
            data-testid="restart"
          >
            Applying restarts the running workspace: open editors and terminals reconnect, running
            processes end. Files in your home directory stay.
          </v-alert>
        </template>

        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>

      <v-card-actions>
        <v-btn v-if="preview" variant="text" @click="preview = null">Back</v-btn>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          v-if="!preview"
          color="primary"
          :loading="busy"
          :disabled="mode === 'template' && !templateName"
          data-testid="review"
          @click="review"
        >
          Review
        </v-btn>
        <v-btn v-else color="primary" :loading="busy" data-testid="apply" @click="apply">
          Apply
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
