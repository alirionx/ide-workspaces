<script setup lang="ts">
import { mdiCloudUploadOutline, mdiDelete, mdiKeyChange } from '@mdi/js';
import { onMounted, ref } from 'vue';
import { backupsApi, type BackupTargetState } from '../../api/backups';
import ErrorAlert from '../ErrorAlert.vue';
import BackupPasswordDialog from './BackupPasswordDialog.vue';
import BackupTargetDialog from './BackupTargetDialog.vue';
import { busy, formatTime, targetPhase } from './backups';
import { useRefresh } from './refresh';

// The own backup target on the Account page (FP14-F-01 to FP14-F-04, ADR-0022).
const props = defineProps<{ username: string }>();

const state = ref<BackupTargetState | null>(null);
const loadError = ref<unknown>(null);
const error = ref<unknown>(null);
const dialog = ref(false);
const confirmRemove = ref(false);
const removing = ref(false);
// The generated password, held only until the user confirms having stored it.
const password = ref('');

async function load(): Promise<void> {
  try {
    state.value = await backupsApi.target();
    loadError.value = null;
  } catch (e) {
    loadError.value = e;
  }
  schedule();
}
const schedule = useRefresh(load, () => busy(state.value?.target));

onMounted(load);

function saved({ password: generated, ...rest }: BackupTargetState): void {
  state.value = rest;
  password.value = generated ?? '';
  schedule();
}

async function remove(): Promise<void> {
  removing.value = true;
  error.value = null;
  try {
    await backupsApi.removeTarget();
    confirmRemove.value = false;
    await load();
  } catch (e) {
    error.value = e;
  } finally {
    removing.value = false;
  }
}
</script>

<template>
  <v-card class="mb-4" max-width="760" title="Backup target">
    <v-card-text>
      <p class="text-body-medium mb-3">
        Your own S3 bucket for backups of your workspaces. Backups are encrypted before they leave
        the cluster. The keys are never shown again; use keys that can only reach this bucket.
      </p>
      <ErrorAlert :error="loadError" class="mb-3" />
      <v-alert
        v-if="state && !state.enabled"
        type="info"
        variant="tonal"
        density="compact"
        data-testid="backups-off"
      >
        Backups are turned off in this installation.
      </v-alert>
      <template v-else-if="state?.target">
        <v-table density="compact" class="mb-3" data-testid="backup-target">
          <tbody>
            <tr>
              <th>State</th>
              <td>
                <v-chip
                  size="small"
                  label
                  :color="targetPhase(state.target).color"
                  data-testid="backup-target-phase"
                  >{{ targetPhase(state.target).label }}</v-chip
                >
                <span v-if="state.target.checkedAt" class="text-body-small ml-2">
                  checked {{ formatTime(state.target.checkedAt) }}
                </span>
              </td>
            </tr>
            <tr>
              <th>Endpoint</th>
              <td>
                {{ state.target.endpoint
                }}{{ state.target.region ? ` (${state.target.region})` : '' }}
              </td>
            </tr>
            <tr>
              <th>Bucket and prefix</th>
              <td>{{ state.target.bucket }}/{{ state.target.prefix }}</td>
            </tr>
            <tr v-if="state.target.caCertificate" data-testid="backup-target-ca">
              <th>CA certificate</th>
              <td>own certificate, in addition to the public CAs</td>
            </tr>
          </tbody>
        </v-table>
        <v-alert
          v-if="state.target.phase === 'Failed'"
          type="error"
          variant="tonal"
          density="compact"
          class="mb-3"
          data-testid="backup-target-message"
        >
          The target cannot be used: {{ state.target.message }}.
        </v-alert>
        <p
          v-else-if="state.target.message"
          class="text-body-small mb-3"
          data-testid="backup-target-note"
        >
          Note: {{ state.target.message }}.
        </p>
        <v-btn
          :prepend-icon="mdiKeyChange"
          class="mr-2"
          data-testid="change-backup-target"
          @click="dialog = true"
          >Change</v-btn
        >
        <v-btn
          :prepend-icon="mdiDelete"
          variant="text"
          color="error"
          data-testid="remove-backup-target"
          @click="
            confirmRemove = true;
            error = null;
          "
          >Remove</v-btn
        >
      </template>
      <template v-else-if="state">
        <p class="text-body-medium text-medium-emphasis mb-3" data-testid="backup-target-none">
          No backup target yet: your workspaces are not backed up.
        </p>
        <v-btn
          :prepend-icon="mdiCloudUploadOutline"
          data-testid="add-backup-target"
          @click="dialog = true"
          >Set up</v-btn
        >
      </template>
    </v-card-text>

    <BackupTargetDialog
      v-model="dialog"
      :target="state?.target ?? null"
      :username="props.username"
      @saved="saved"
    />
    <BackupPasswordDialog :password="password" @stored="password = ''" />

    <v-dialog v-model="confirmRemove" max-width="520">
      <v-card title="Remove the backup target?">
        <v-card-text>
          <p class="mb-2">
            Your workspaces are no longer backed up, and the list of backups disappears here. The
            backups stay in the bucket.
          </p>
          <p>
            To list and restore them again, connect the bucket later with its
            <strong>encryption password</strong>. Make sure you have it.
          </p>
          <ErrorAlert :error="error" class="mt-3" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirmRemove = false">Cancel</v-btn>
          <v-btn
            color="error"
            :loading="removing"
            data-testid="confirm-remove-target"
            @click="remove"
            >Remove</v-btn
          >
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-card>
</template>
