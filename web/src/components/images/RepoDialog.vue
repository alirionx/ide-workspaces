<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import {
  imagesApi,
  type Access,
  type ImageRepo,
  type Provider,
  type RepoRequest,
} from '../../api/images';
import ErrorAlert from '../ErrorAlert.vue';
import { repoNameRule } from './images';

// Links an image repository, or changes the branch and the credentials of a linked one
// (FP11-F-02, FP11-F-03, FP11-F-07). Tokens are write-only: an empty field keeps the stored token.
// "Check access" sends a dry run; the server checks every request again.
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ repo: ImageRepo | null }>();
const emit = defineEmits<{ saved: [repo: ImageRepo] }>();

const name = ref('');
const provider = ref<Provider>('github');
const url = ref('');
const branch = ref('');
const token = ref('');
const registryUser = ref('');
const registryToken = ref('');
const pullUser = ref('');
const pullToken = ref('');
const removePull = ref(false);
const busy = ref(false);
const checking = ref(false);
const error = ref<unknown>(null);
const checked = ref<Access | null>(null);

const editing = computed(() => props.repo !== null);
const gitea = computed(() => provider.value === 'gitea');

const urlHint = computed(() =>
  gitea.value
    ? 'https://<Gitea host>/<owner>/<repository>, without .git. Images go to <Gitea host>/<owner>. No default.'
    : 'https://github.com/<owner>/<repository>, without .git. Images go to ghcr.io/<owner>. No default.',
);
const tokenHint = computed(() => {
  const keep = editing.value ? ' Leave empty to keep the stored token.' : ' No default.';
  return gitea.value
    ? `A Gitea access token with write:repository.${keep}`
    : `A fine-grained personal access token for this repository with Contents, Workflows and Actions (read and write) and Metadata (read).${keep}`;
});

watch(open, (value) => {
  if (!value) return;
  const r = props.repo;
  name.value = r?.name ?? '';
  provider.value = r?.provider ?? 'github';
  url.value = r?.url ?? '';
  branch.value = r?.branch ?? 'main';
  token.value = '';
  registryUser.value = '';
  registryToken.value = '';
  pullUser.value = '';
  pullToken.value = '';
  removePull.value = false;
  error.value = null;
  checked.value = null;
});

const pairsComplete = computed(
  () =>
    (registryUser.value.trim() !== '') === (registryToken.value !== '') &&
    (pullUser.value.trim() !== '') === (pullToken.value !== ''),
);
const valid = computed(() => {
  if (!pairsComplete.value || branch.value.trim() === '') return false;
  if (editing.value) return true;
  return (
    repoNameRule(name.value) === true &&
    url.value.trim() !== '' &&
    token.value !== '' &&
    (!gitea.value || registryToken.value !== '')
  );
});

function body(dryRun: boolean): RepoRequest {
  const req: RepoRequest = { branch: branch.value.trim(), dryRun };
  if (!editing.value) {
    Object.assign(req, {
      name: name.value.trim(),
      provider: provider.value,
      url: url.value.trim(),
    });
  }
  if (token.value) req.token = token.value;
  if (gitea.value && registryToken.value) {
    req.registryUser = registryUser.value.trim();
    req.registryToken = registryToken.value;
  }
  if (removePull.value) req.removePullCredentials = true;
  else if (pullToken.value) {
    req.pullUser = pullUser.value.trim();
    req.pullToken = pullToken.value;
  }
  return req;
}

async function send(dryRun: boolean): Promise<ImageRepo> {
  return props.repo
    ? imagesApi.updateRepo(props.repo.name, body(dryRun))
    : imagesApi.link(body(dryRun));
}

async function check(): Promise<void> {
  checking.value = true;
  error.value = null;
  checked.value = null;
  try {
    checked.value = (await send(true)).access ?? { ok: true };
  } catch (e) {
    error.value = e;
  } finally {
    checking.value = false;
  }
}

async function save(): Promise<void> {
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
  <v-dialog v-model="open" max-width="720" scrollable>
    <v-card
      :title="editing ? `Settings of ${repo?.name}` : 'Link an image repository'"
      data-testid="repo-dialog"
    >
      <v-card-text>
        <template v-if="!editing">
          <v-text-field
            v-model="name"
            label="Name"
            :rules="[repoNameRule]"
            hint="How templates and this page refer to the repository, e.g. devboxes; 1–40 lowercase letters, digits or dashes. It cannot be changed later. No default."
            persistent-hint
            autofocus
            class="mb-3"
            data-testid="field-repo-name"
          />
          <v-btn-toggle
            v-model="provider"
            mandatory
            density="compact"
            variant="outlined"
            class="mb-1"
            data-testid="field-provider"
          >
            <v-btn value="github">GitHub</v-btn>
            <v-btn value="gitea">Gitea</v-btn>
          </v-btn-toggle>
          <p class="text-body-small text-medium-emphasis mb-3">
            Where the repository lives; its CI builds the images. Default: GitHub.
          </p>
          <v-text-field
            v-model="url"
            label="Repository URL"
            :hint="urlHint"
            persistent-hint
            class="mb-3"
            data-testid="field-repo-url"
          />
        </template>
        <div v-else class="mb-4 text-body-medium">
          <a :href="repo?.url" target="_blank" rel="noopener">{{ repo?.url }}</a> · images go to
          <code>{{ repo?.registry }}</code>
        </div>

        <v-text-field
          v-model="branch"
          label="Branch"
          hint="Receives the commits of this page and triggers the builds. Default: main."
          persistent-hint
          class="mb-3"
          data-testid="field-branch"
        />
        <v-text-field
          v-model="token"
          :label="editing ? 'New repository token' : 'Repository token'"
          type="password"
          autocomplete="off"
          :hint="tokenHint"
          persistent-hint
          class="mb-3"
          data-testid="field-token"
        />

        <template v-if="gitea">
          <div class="text-title-small mt-2">Registry push credentials</div>
          <p class="text-body-small text-medium-emphasis mb-2">
            Gitea's job token cannot push packages, so the workflow logs in with these; they are
            stored as the repository's Actions secrets, not in the cluster.
            {{ editing ? 'Leave empty to keep them.' : 'Required.' }}
          </p>
          <div class="d-flex flex-wrap ga-3 mb-3">
            <v-text-field
              v-model="registryUser"
              label="Registry user"
              hint="A Gitea user that may write packages of the owner. No default."
              persistent-hint
              class="pair-field"
              data-testid="field-registry-user"
            />
            <v-text-field
              v-model="registryToken"
              label="Registry token"
              type="password"
              autocomplete="off"
              hint="An access token of that user with write:package. No default."
              persistent-hint
              class="pair-field"
              data-testid="field-registry-token"
            />
          </div>
        </template>

        <div class="text-title-small mt-2">Pull credentials</div>
        <p class="text-body-small text-medium-emphasis mb-2">
          For private images: workspaces pull with them. For GHCR a personal access token (classic)
          with read:packages, ideally of a machine user.
          <template v-if="repo?.pullCredentials">
            Set; leave empty to keep them. Changing whether they are set restarts the running
            workspaces of the repository's templates.
          </template>
          <template v-else>
            Default: none (public images). Setting them later restarts the running workspaces of the
            repository's templates.
          </template>
        </p>
        <div v-if="!removePull" class="d-flex flex-wrap ga-3 mb-2">
          <v-text-field
            v-model="pullUser"
            label="Pull user"
            hint="The registry user, e.g. your GitHub username. No default."
            persistent-hint
            class="pair-field"
            data-testid="field-pull-user"
          />
          <v-text-field
            v-model="pullToken"
            label="Pull token"
            type="password"
            autocomplete="off"
            hint="A token that may read the images. No default."
            persistent-hint
            class="pair-field"
            data-testid="field-pull-token"
          />
        </div>
        <v-checkbox
          v-if="repo?.pullCredentials"
          v-model="removePull"
          label="Remove the pull credentials"
          hint="Workspaces then pull anonymously. Default: off."
          persistent-hint
          data-testid="field-remove-pull"
        />
        <p v-if="!pairsComplete" class="text-body-small text-error mt-2">
          Enter user and token together.
        </p>

        <v-alert
          v-if="checked?.ok"
          type="success"
          variant="tonal"
          density="compact"
          class="mt-3"
          data-testid="access-ok"
        >
          Access works{{ checked.private ? ' (private repository)' : ''
          }}{{ checked.empty ? '; the repository is empty' : '' }}.
        </v-alert>
        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>

      <v-card-actions>
        <v-btn
          variant="text"
          :loading="checking"
          :disabled="!valid"
          data-testid="check-access"
          @click="check"
        >
          Check access
        </v-btn>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          color="primary"
          :loading="busy"
          :disabled="!valid"
          data-testid="save-repo"
          @click="save"
        >
          {{ editing ? 'Save' : 'Link' }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.pair-field {
  flex: 1 1 260px;
}
</style>
