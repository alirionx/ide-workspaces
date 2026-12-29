<script setup lang="ts">
import {
  mdiAccountPlus,
  mdiDelete,
  mdiDotsVertical,
  mdiKeyVariant,
  mdiPencil,
  mdiRefresh,
} from '@mdi/js';
import { onMounted, ref } from 'vue';
import { usersApi, type User } from '../api/users';
import ErrorAlert from '../components/ErrorAlert.vue';
import PageHeader from '../components/PageHeader.vue';
import CreateUserDialog from '../components/users/CreateUserDialog.vue';
import EditUserDialog from '../components/users/EditUserDialog.vue';
import ResetPasswordDialog from '../components/users/ResetPasswordDialog.vue';
import { useRows } from '../components/limits/limits';
import { roleTitle } from '../components/users/roles';
import { useAuthStore } from '../stores/auth';

// User administration for admins (FP4-F-12).
const auth = useAuthStore();

const users = ref<User[]>([]);
const loading = ref(false);
const error = ref<unknown>(null);
const search = ref('');
const notice = ref('');

const selected = ref<User | null>(null);
const createOpen = ref(false);
const editOpen = ref(false);
const resetOpen = ref(false);
const deleteOpen = ref(false);
const deleting = ref(false);
const deleteError = ref<unknown>(null);

const headers = [
  { title: 'Username', key: 'username' },
  { title: 'Email', key: 'email' },
  { title: 'Role', key: 'role' },
  { title: 'Sign-in', key: 'authType' },
  { title: 'Status', key: 'status', sortable: false },
  { title: 'In use', key: 'used', sortable: false },
  { title: 'Last sign-in', key: 'lastLogin' },
  { title: '', key: 'actions', sortable: false, align: 'end' as const },
];

async function load(): Promise<void> {
  loading.value = true;
  error.value = null;
  try {
    users.value = await usersApi.list();
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
}

onMounted(load);

function isSelf(user: User | null): boolean {
  return user?.username === auth.me?.username;
}

function open(user: User, dialog: 'edit' | 'reset' | 'delete'): void {
  selected.value = user;
  deleteError.value = null;
  ({ edit: editOpen, reset: resetOpen, delete: deleteOpen })[dialog].value = true;
}

function replace(user: User, message: string): void {
  const i = users.value.findIndex((u) => u.username === user.username);
  if (i >= 0) users.value[i] = user;
  else users.value = [...users.value, user].sort((a, b) => a.username.localeCompare(b.username));
  notice.value = message;
}

async function confirmDelete(): Promise<void> {
  if (!selected.value) return;
  deleting.value = true;
  deleteError.value = null;
  try {
    await usersApi.remove(selected.value.username);
    users.value = users.value.filter((u) => u.username !== selected.value?.username);
    notice.value = `Deleted ${selected.value.username}.`;
    deleteOpen.value = false;
  } catch (e) {
    deleteError.value = e;
  } finally {
    deleting.value = false;
  }
}

// What the user has in use, with the limit where there is one (FP9-F-15).
function useOf(user: User) {
  return useRows({ limits: user.effectiveLimits, used: user.used, retainedStorage: '0' }, true);
}

function formatTime(value?: string): string {
  return value ? new Date(value).toLocaleString() : 'never';
}
</script>

<template>
  <PageHeader title="Users" subtitle="Who may sign in, and with which role">
    <v-text-field
      v-model="search"
      label="Search"
      density="compact"
      hide-details
      clearable
      max-width="260"
    />
    <v-btn :icon="mdiRefresh" variant="text" aria-label="Reload the users" @click="load" />
    <v-btn color="primary" :prepend-icon="mdiAccountPlus" @click="createOpen = true">
      New user
    </v-btn>
  </PageHeader>

  <ErrorAlert :error="error" class="mb-4" />

  <v-data-table
    :headers="headers"
    :items="users"
    :search="search"
    :loading="loading"
    item-value="username"
    density="comfortable"
    data-testid="users-table"
  >
    <template #[`item.username`]="{ item }">
      <div class="font-weight-medium">{{ item.username }}</div>
      <div v-if="item.displayName" class="text-body-small text-medium-emphasis">
        {{ item.displayName }}
      </div>
    </template>
    <template #[`item.role`]="{ item }">
      <v-chip v-if="item.role !== 'user'" size="small" color="primary" label>
        {{ roleTitle(item.role) }}
      </v-chip>
      <span v-else>User</span>
    </template>
    <template #[`item.authType`]="{ item }">
      {{ item.authType === 'oidc' ? 'Identity provider' : 'Local password' }}
    </template>
    <template #[`item.status`]="{ item }">
      <div class="d-flex flex-wrap ga-1">
        <v-chip v-if="item.disabled" size="small" color="error" label>Disabled</v-chip>
        <v-chip v-if="item.mustChangePassword" size="small" color="warning" label>
          Password change due
        </v-chip>
        <v-chip v-if="!item.namespaceReady && !item.disabled" size="small" label>
          Setting up
        </v-chip>
        <span v-if="!item.disabled && !item.mustChangePassword && item.namespaceReady">Active</span>
      </div>
    </template>
    <template #[`item.used`]="{ item }">
      <div class="text-body-small use" :data-testid="`use-${item.username}`">
        <span v-for="row in useOf(item)" :key="row.kind" :class="{ 'text-error': row.over }">
          {{ row.title }} {{ row.used }}<template v-if="row.limit"> of {{ row.limit }}</template>
        </span>
      </div>
      <v-chip v-if="item.limits" size="x-small" label class="mt-1">Own limits</v-chip>
    </template>
    <template #[`item.lastLogin`]="{ item }">{{ formatTime(item.lastLogin) }}</template>
    <template #[`item.actions`]="{ item }">
      <v-menu>
        <template #activator="{ props }">
          <v-btn
            v-bind="props"
            :icon="mdiDotsVertical"
            variant="text"
            size="small"
            :aria-label="`Actions for ${item.username}`"
          />
        </template>
        <v-list density="compact">
          <v-list-item :prepend-icon="mdiPencil" title="Edit" @click="open(item, 'edit')" />
          <v-list-item
            v-if="item.authType === 'local' && !isSelf(item)"
            :prepend-icon="mdiKeyVariant"
            title="Reset password"
            @click="open(item, 'reset')"
          />
          <v-list-item
            v-if="!isSelf(item)"
            :prepend-icon="mdiDelete"
            title="Delete"
            base-color="error"
            @click="open(item, 'delete')"
          />
        </v-list>
      </v-menu>
    </template>
  </v-data-table>

  <CreateUserDialog v-model="createOpen" @created="(u) => replace(u, `Created ${u.username}.`)" />
  <EditUserDialog
    v-model="editOpen"
    :user="selected"
    :self="isSelf(selected)"
    @saved="(u) => replace(u, `Saved ${u.username}.`)"
  />
  <ResetPasswordDialog
    v-model="resetOpen"
    :user="selected"
    @saved="(u) => replace(u, `Reset the password of ${u.username}.`)"
  />

  <v-dialog v-model="deleteOpen" max-width="480">
    <v-card v-if="selected" :title="`Delete ${selected.username}?`">
      <v-card-text>
        <p class="mb-3">
          The user and their namespace are removed. This is refused while the user still has
          workspaces or kept home volumes; disable the user to keep their data.
        </p>
        <ErrorAlert :error="deleteError" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="deleteOpen = false">Cancel</v-btn>
        <v-btn color="error" :loading="deleting" @click="confirmDelete">Delete</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>

  <v-snackbar
    :model-value="notice !== ''"
    :timeout="3000"
    color="success"
    @update:model-value="(v: boolean) => !v && (notice = '')"
  >
    {{ notice }}
  </v-snackbar>
</template>

<style scoped>
.use {
  display: grid;
  grid-template-columns: repeat(2, max-content);
  column-gap: 12px;
  white-space: nowrap;
}
</style>
