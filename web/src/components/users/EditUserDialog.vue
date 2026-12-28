<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import type { Role } from '../../api/auth';
import { roleHint, roleItems } from './roles';
import { gitCredentialsApi, type GitCredentials } from '../../api/gitCredentials';
import { backupsApi, type Backups } from '../../api/backups';
import { usersApi, type User } from '../../api/users';
import BackupTable from '../backups/BackupTable.vue';
import { targetPhase } from '../backups/backups';
import ErrorAlert from '../ErrorAlert.vue';

// Changes role, profile and the disabled flag of a user (FP4-F-12). Disabling ends the user's
// sessions and stops their workspaces (FP4-F-11, FP4-F-17).
const props = defineProps<{ user: User | null; self: boolean }>();
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ saved: [user: User] }>();

const displayName = ref('');
const email = ref('');
const role = ref<Role>('user');
const disabled = ref(false);
const busy = ref(false);
const error = ref<unknown>(null);
// The hosts of the user's Git credentials, read-only (FP13-F-03); null while loading or failed.
const git = ref<GitCredentials | null>(null);
// The user's backup target and backups, read-only (FP14-F-12).
const backups = ref<Backups | null>(null);

watch(open, async (value) => {
  if (!value || !props.user) return;
  displayName.value = props.user.displayName ?? '';
  email.value = props.user.email ?? '';
  role.value = props.user.role;
  disabled.value = props.user.disabled;
  error.value = null;
  git.value = backups.value = null;
  // Only informative; the dialog works without them.
  const [g, b] = await Promise.allSettled([
    gitCredentialsApi.listOf(props.user.username),
    backupsApi.listOf(props.user.username),
  ]);
  if (g.status === 'fulfilled') git.value = g.value;
  if (b.status === 'fulfilled') backups.value = b.value;
});

const disabling = computed(() => disabled.value && !props.user?.disabled);

async function submit(): Promise<void> {
  if (!props.user) return;
  busy.value = true;
  error.value = null;
  try {
    const user = await usersApi.update(props.user.username, {
      displayName: displayName.value,
      email: email.value,
      role: role.value,
      disabled: disabled.value,
    });
    emit('saved', user);
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="640">
    <v-card v-if="user" :title="`Edit ${user.username}`">
      <v-form @submit.prevent="submit">
        <v-card-text>
          <v-text-field
            v-model="displayName"
            label="Display name"
            hint="Shown in the app. Default: empty."
            persistent-hint
            class="mb-3"
          />
          <v-text-field
            v-model="email"
            label="Email"
            type="email"
            hint="For information only; accounts are never linked by email. Default: empty."
            persistent-hint
            class="mb-3"
          />
          <v-select
            v-model="role"
            label="Role"
            :items="roleItems"
            :disabled="self"
            :hint="self ? 'You cannot change your own role.' : roleHint"
            persistent-hint
            class="mb-3"
          />
          <v-switch
            v-model="disabled"
            label="Disabled"
            color="error"
            :disabled="self"
            :hint="
              self
                ? 'You cannot disable yourself.'
                : 'A disabled user cannot sign in; their workspaces are stopped. Default: off.'
            "
            persistent-hint
            inset
            class="mb-3"
          />
          <v-alert v-if="disabling" type="warning" variant="tonal" density="compact" class="mb-3">
            {{ user.username }} will be signed out everywhere, and their running workspaces will
            stop. Enabling the user again restores them.
          </v-alert>
          <div v-if="git?.enabled" class="mb-3" data-testid="user-git-credentials">
            <div class="text-title-small">Git credentials</div>
            <div class="text-body-medium">
              <template v-if="git.credentials.length">
                {{ git.credentials.map((c) => `${c.host} (${c.username})`).join(', ') }}
              </template>
              <template v-else>None.</template>
            </div>
            <div class="text-body-small text-medium-emphasis">
              Only {{ user.username }} can change them, on their Account page.
            </div>
          </div>
          <div v-if="backups?.enabled" class="mb-3" data-testid="user-backups">
            <div class="text-title-small">Backups</div>
            <div v-if="backups.target" class="text-body-medium">
              {{ backups.target.endpoint }}, {{ backups.target.bucket }}/{{ backups.target.prefix }}
              <v-chip size="x-small" label :color="targetPhase(backups.target).color">{{
                targetPhase(backups.target).label
              }}</v-chip>
              {{ backups.target.message }}
            </div>
            <div v-else class="text-body-medium">No backup target.</div>
            <BackupTable
              v-if="backups.backups.length"
              :backups="backups.backups"
              readonly
              class="user-backups"
            />
            <div class="text-body-small text-medium-emphasis">
              Only {{ user.username }} can start, restore or delete them.
            </div>
          </div>
          <ErrorAlert :error="error" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="open = false">Cancel</v-btn>
          <v-btn type="submit" :color="disabling ? 'error' : 'primary'" :loading="busy">Save</v-btn>
        </v-card-actions>
      </v-form>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.user-backups {
  max-height: 240px;
  overflow: auto;
}
</style>
