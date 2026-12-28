<script setup lang="ts">
import { mdiKeyVariant } from '@mdi/js';
import { computed, ref, watch } from 'vue';
import BackupTargetCard from '../components/backups/BackupTargetCard.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
import PageHeader from '../components/PageHeader.vue';
import GitCredentialsCard from '../components/users/GitCredentialsCard.vue';
import { dotfilesPlaceholder, dotfilesRule } from '../components/workspaces/repoUrl';
import { roleTitle } from '../components/users/roles';
import { useAuthStore } from '../stores/auth';

// The own account (FP12-F-08): profile read-only, the Git credentials (FP13-F-01), the backup target (FP14-F-01), and the dotfiles
// repository applied once to each new workspace. Profile fields come from an admin or the identity
// provider.
const auth = useAuthStore();

const dotfilesRepo = ref('');
const busy = ref(false);
const saved = ref(false);
const error = ref<unknown>(null);

watch(
  () => auth.me?.dotfilesRepo,
  (value) => {
    dotfilesRepo.value = value ?? '';
  },
  { immediate: true },
);

const changed = computed(() => dotfilesRepo.value.trim() !== (auth.me?.dotfilesRepo ?? ''));

async function save(): Promise<void> {
  busy.value = true;
  saved.value = false;
  error.value = null;
  try {
    await auth.updateSettings({ dotfilesRepo: dotfilesRepo.value.trim() });
    saved.value = true;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <PageHeader
    title="Account"
    subtitle="Your profile, credentials and defaults for new workspaces"
  />

  <v-card v-if="auth.me" class="mb-4" max-width="760" title="Profile">
    <v-card-text>
      <v-table density="compact">
        <tbody>
          <tr>
            <th>Username</th>
            <td data-testid="account-username">{{ auth.me.username }}</td>
          </tr>
          <tr>
            <th>Display name</th>
            <td>{{ auth.me.displayName || '–' }}</td>
          </tr>
          <tr>
            <th>Email</th>
            <td>{{ auth.me.email || '–' }}</td>
          </tr>
          <tr>
            <th>Role</th>
            <td>{{ roleTitle(auth.me.role) }}</td>
          </tr>
          <tr>
            <th>Sign-in</th>
            <td>
              {{ auth.me.authType === 'local' ? 'Password' : 'Identity provider' }}
            </td>
          </tr>
        </tbody>
      </v-table>
      <p class="text-body-small text-medium-emphasis mt-2">
        <template v-if="auth.me.authType === 'local'"
          >Ask an admin to change these fields.</template
        >
        <template v-else>These fields come from your identity provider.</template>
      </p>
    </v-card-text>
    <v-card-actions v-if="auth.me.authType === 'local'">
      <v-btn :prepend-icon="mdiKeyVariant" :to="{ name: 'change-password' }">Change password</v-btn>
    </v-card-actions>
  </v-card>

  <GitCredentialsCard v-if="auth.me" :username="auth.me.username" />

  <BackupTargetCard v-if="auth.me" :username="auth.me.username" />

  <v-card v-if="auth.me" max-width="760" title="Dotfiles">
    <v-card-text>
      <p class="text-body-medium mb-3">
        A dotfiles repository holds your shell and tool settings, such as aliases, the Git
        configuration or editor settings. Each new workspace applies it once at its first start; you
        can change or clear it in the create wizard.
      </p>
      <v-form @submit.prevent="save">
        <v-text-field
          v-model="dotfilesRepo"
          label="Dotfiles repository"
          :rules="[dotfilesRule]"
          :placeholder="dotfilesPlaceholder"
          hint="https:// repository, e.g. https://github.com/you/dotfiles.git; a private one needs Git credentials for its host above. Default: none."
          persistent-hint
          clearable
          class="mb-3"
          data-testid="field-dotfiles"
        />
        <v-expansion-panels variant="accordion" class="mb-3">
          <v-expansion-panel title="How it is applied">
            <v-expansion-panel-text class="text-body-medium">
              <p class="mb-2">
                The repository is cloned into <code>~/.dotfiles</code>. Then the first of these
                scripts that exists runs, without input and for at most 4 minutes:
                <code>install.sh</code>, <code>install</code>, <code>bootstrap.sh</code>,
                <code>bootstrap</code>, <code>script/bootstrap</code>, <code>setup.sh</code>,
                <code>setup</code>, <code>script/setup</code>.
              </p>
              <p class="mb-2">
                Without a script, its files and folders starting with a dot (except
                <code>.git</code>) are linked into your home; files they replace are moved to
                <code>~/.dotfiles-backup</code>.
              </p>
              <p>
                The output is in <code>~/.dotfiles.log</code>. A failure never stops the workspace
                from starting. To apply the dotfiles again, delete <code>~/.dotfiles</code> and
                restart the workspace.
              </p>
            </v-expansion-panel-text>
          </v-expansion-panel>
        </v-expansion-panels>
        <ErrorAlert :error="error" class="mb-3" />
        <v-alert
          v-if="saved && !changed"
          type="success"
          variant="tonal"
          density="compact"
          class="mb-3"
          data-testid="saved"
        >
          Saved. New workspaces use it; existing ones keep what they applied.
        </v-alert>
        <v-btn
          type="submit"
          color="primary"
          :loading="busy"
          :disabled="!changed || dotfilesRule(dotfilesRepo) !== true"
          data-testid="save-dotfiles"
        >
          Save
        </v-btn>
      </v-form>
    </v-card-text>
  </v-card>
</template>
