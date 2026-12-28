<script setup lang="ts">
import { onMounted, ref } from 'vue';
import { useRouter } from 'vue-router';
import { backupsApi, type Backup, type Backups } from '../api/backups';
import BackupContents from '../components/backups/BackupContents.vue';
import BackupTable from '../components/backups/BackupTable.vue';
import { backupTime, busy, formatTime, targetPhase } from '../components/backups/backups';
import { useRefresh } from '../components/backups/refresh';
import ErrorAlert from '../components/ErrorAlert.vue';
import PageHeader from '../components/PageHeader.vue';
import CreateWorkspaceDialog from '../components/workspaces/CreateWorkspaceDialog.vue';

// The own backups, also of deleted workspaces (FP14-F-11), with restore (FP14-F-10) and delete
// (FP14-F-09).
const router = useRouter();

const data = ref<Backups | null>(null);
const loadError = ref<unknown>(null);
const restoreOpen = ref(false);
const restoring = ref<Backup | undefined>(undefined);
const toDelete = ref<Backup | null>(null);
const deleting = ref(false);
const deleteError = ref<unknown>(null);

async function load(): Promise<void> {
  try {
    data.value = await backupsApi.list();
    loadError.value = null;
  } catch (e) {
    loadError.value = e;
  }
  schedule();
}
const schedule = useRefresh(load, () => busy(data.value?.target, data.value?.backups));

onMounted(load);

function restore(b: Backup): void {
  restoring.value = b;
  restoreOpen.value = true;
}

function askDelete(b: Backup): void {
  toDelete.value = b;
  deleteError.value = null;
}

async function remove(): Promise<void> {
  if (!toDelete.value) return;
  deleting.value = true;
  deleteError.value = null;
  try {
    await backupsApi.remove(toDelete.value.name);
    toDelete.value = null;
    await load();
  } catch (e) {
    deleteError.value = e;
  } finally {
    deleting.value = false;
  }
}
</script>

<template>
  <PageHeader title="Backups" subtitle="Backups of your workspaces in your own S3 bucket" />
  <ErrorAlert :error="loadError" class="mb-4" />
  <v-progress-linear v-if="!data && !loadError" indeterminate class="mb-4" />

  <template v-if="data">
    <v-alert v-if="!data.enabled" type="info" variant="tonal" data-testid="backups-off">
      Backups are turned off in this installation.
    </v-alert>
    <v-empty-state
      v-else-if="!data.target"
      title="No backup target yet"
      text="Backups go to your own S3 bucket. Set it up on the Account page; if the bucket already holds your backups, connect it there with its password."
      data-testid="no-target"
    >
      <template #actions>
        <v-btn color="primary" :to="{ name: 'account' }">Set up</v-btn>
      </template>
    </v-empty-state>
    <template v-else>
      <p class="text-body-medium mb-3">
        Target: {{ data.target.bucket }}/{{ data.target.prefix }}
        <v-chip size="small" label :color="targetPhase(data.target).color" class="ml-1">{{
          targetPhase(data.target).label
        }}</v-chip>
      </p>
      <v-alert
        v-if="data.target.phase === 'Failed'"
        type="error"
        variant="tonal"
        density="compact"
        class="mb-3"
        data-testid="target-problem"
      >
        No backups run: {{ data.target.message }}. Correct the target on the Account page.
      </v-alert>
      <BackupContents class="mb-4" />
      <BackupTable
        v-if="data.backups.length"
        :backups="data.backups"
        @restore="restore"
        @delete="askDelete"
      />
      <v-empty-state
        v-else
        title="No backups yet"
        text="Start one with “Back up now” in the menu of a workspace, or set a schedule there."
        data-testid="no-backups"
      />
    </template>
  </template>

  <CreateWorkspaceDialog
    v-model="restoreOpen"
    :restore="restoring"
    @created="router.push({ name: 'home' })"
  />

  <v-dialog
    :model-value="toDelete !== null"
    max-width="480"
    @update:model-value="(v: boolean) => !v && (toDelete = null)"
  >
    <v-card v-if="toDelete" title="Delete this backup?">
      <v-card-text>
        <p>
          The backup of <strong>{{ toDelete.workspace }}</strong> from
          {{ formatTime(backupTime(toDelete)) }} is deleted from the bucket for good.
        </p>
        <ErrorAlert :error="deleteError" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="toDelete = null">Cancel</v-btn>
        <v-btn color="error" :loading="deleting" data-testid="confirm-delete-backup" @click="remove"
          >Delete</v-btn
        >
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
