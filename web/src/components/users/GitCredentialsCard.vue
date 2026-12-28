<script setup lang="ts">
import { mdiDelete, mdiKeyChange, mdiPlus } from '@mdi/js';
import { onMounted, ref } from 'vue';
import {
  gitCredentialsApi,
  type GitCredential,
  type GitCredentials,
} from '../../api/gitCredentials';
import ErrorAlert from '../ErrorAlert.vue';
import GitCredentialDialog from './GitCredentialDialog.vue';

// The own Git credentials on the Account page (FP13-F-01, ADR-0021): every workspace uses them to
// clone private repositories and dotfiles, and for git pull and push in the terminal.
const props = defineProps<{ username: string }>();

const data = ref<GitCredentials | null>(null);
const loadError = ref<unknown>(null);
const error = ref<unknown>(null);
const dialog = ref(false);
const replacing = ref<GitCredential | null>(null);
const deleting = ref('');

async function load(): Promise<void> {
  loadError.value = null;
  try {
    data.value = await gitCredentialsApi.listOwn();
  } catch (e) {
    loadError.value = e;
  }
}

onMounted(load);

function add(): void {
  replacing.value = null;
  dialog.value = true;
}

function replace(c: GitCredential): void {
  replacing.value = c;
  dialog.value = true;
}

async function remove(host: string): Promise<void> {
  deleting.value = host;
  error.value = null;
  try {
    await gitCredentialsApi.remove(host);
    await load();
  } catch (e) {
    error.value = e;
  } finally {
    deleting.value = '';
  }
}
</script>

<template>
  <v-card class="mb-4" max-width="760" title="Git credentials">
    <v-card-text>
      <p class="text-body-medium mb-3">
        Tokens for your Git hosts. Every workspace uses them to clone private repositories and
        dotfiles, and for <code>git pull</code> and <code>git push</code> in the terminal; a change
        reaches running workspaces within about a minute. Tokens are never shown again. Admins see
        your hosts in the user administration, and can read a token inside a workspace they open.
      </p>
      <ErrorAlert :error="loadError" class="mb-3" />
      <v-alert
        v-if="data && !data.enabled"
        type="info"
        variant="tonal"
        density="compact"
        class="mb-3"
        data-testid="git-credentials-off"
      >
        Git credentials are turned off in this installation.
      </v-alert>
      <template v-else-if="data">
        <v-table v-if="data.credentials.length" density="compact" class="mb-3">
          <thead>
            <tr>
              <th>Host</th>
              <th>Username</th>
              <th>Changed</th>
              <th class="text-right">Actions</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="c in data.credentials"
              :key="c.host"
              :data-testid="`git-credential-${c.host}`"
            >
              <td>{{ c.host }}</td>
              <td>{{ c.username }}</td>
              <td>{{ new Date(c.updatedAt).toLocaleString() }}</td>
              <td class="text-right">
                <v-btn
                  :icon="mdiKeyChange"
                  variant="text"
                  size="small"
                  :aria-label="`Replace the token for ${c.host}`"
                  :data-testid="`replace-${c.host}`"
                  @click="replace(c)"
                />
                <v-btn
                  :icon="mdiDelete"
                  variant="text"
                  size="small"
                  :loading="deleting === c.host"
                  :aria-label="`Delete the credentials for ${c.host}`"
                  :data-testid="`delete-${c.host}`"
                  @click="remove(c.host)"
                />
              </td>
            </tr>
          </tbody>
        </v-table>
        <p
          v-else
          class="text-body-medium text-medium-emphasis mb-3"
          data-testid="git-credentials-none"
        >
          No Git credentials yet: workspaces clone public repositories only.
        </p>
        <ErrorAlert :error="error" class="mb-3" />
        <v-btn :prepend-icon="mdiPlus" data-testid="add-git-credential" @click="add">Add</v-btn>
      </template>
    </v-card-text>
    <GitCredentialDialog
      v-model="dialog"
      :replace="replacing"
      :default-username="props.username"
      @saved="data = $event"
    />
  </v-card>
</template>
