<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import {
  gitCredentialsApi,
  hostRule,
  tokenRule,
  usernameRule,
  type GitCredential,
  type GitCredentials,
} from '../../api/gitCredentials';
import ErrorAlert from '../ErrorAlert.vue';

// Adds the token of a host or replaces it (FP13-F-01). A replacement keeps the host and needs the
// token again; the server never returns it.
const props = defineProps<{ replace: GitCredential | null; defaultUsername: string }>();
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ saved: [credentials: GitCredentials] }>();

const host = ref('');
const username = ref('');
const token = ref('');
const busy = ref(false);
const error = ref<unknown>(null);

watch(open, (value) => {
  if (!value) return;
  host.value = props.replace?.host ?? '';
  username.value = props.replace?.username ?? props.defaultUsername;
  token.value = '';
  error.value = null;
});

const valid = computed(
  () =>
    hostRule(host.value) === true &&
    usernameRule(username.value) === true &&
    tokenRule(token.value) === true,
);

async function submit(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    const saved = await gitCredentialsApi.put(host.value.trim().toLowerCase(), {
      username: username.value.trim(),
      token: token.value,
    });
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
  <v-dialog v-model="open" max-width="560">
    <v-card :title="replace ? `Replace the token for ${replace.host}` : 'Add Git credentials'">
      <v-form @submit.prevent="submit">
        <v-card-text>
          <v-text-field
            v-model="host"
            label="Host"
            :rules="[hostRule]"
            :disabled="!!replace"
            hint="The Git host, e.g. github.com or git.example.com:3000; the token is used for every repository there. No default."
            persistent-hint
            autofocus
            class="mb-3"
            data-testid="field-git-host"
          />
          <v-text-field
            v-model="username"
            label="Username"
            :rules="[usernameRule]"
            hint="Your account name on the host. Default: your username here."
            persistent-hint
            class="mb-3"
            data-testid="field-git-username"
          />
          <v-text-field
            v-model="token"
            label="Token"
            type="password"
            :rules="[tokenRule]"
            hint="Stored in a Kubernetes Secret and never shown again. No default."
            persistent-hint
            autocomplete="off"
            class="mb-3"
            data-testid="field-git-token"
          />
          <v-expansion-panels variant="accordion" class="mb-3">
            <v-expansion-panel title="Which token?">
              <v-expansion-panel-text class="text-body-medium">
                <p class="mb-2">
                  <strong>GitHub:</strong> a fine-grained personal access token with access to the
                  repositories you need and the repository permission <em>Contents</em>: read-only
                  to clone, read and write to push.
                </p>
                <p class="mb-2">
                  <strong>Gitea:</strong> an access token with <code>read:repository</code>, or
                  <code>write:repository</code> to push.
                </p>
                <p>
                  <strong>GitLab:</strong> a personal access token with
                  <code>read_repository</code>, or <code>write_repository</code> to push.
                </p>
              </v-expansion-panel-text>
            </v-expansion-panel>
          </v-expansion-panels>
          <ErrorAlert :error="error" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="open = false">Cancel</v-btn>
          <v-btn
            type="submit"
            color="primary"
            :loading="busy"
            :disabled="!valid"
            data-testid="save-git-credential"
            >Save</v-btn
          >
        </v-card-actions>
      </v-form>
    </v-card>
  </v-dialog>
</template>
