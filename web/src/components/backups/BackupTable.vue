<script setup lang="ts">
import { mdiBackupRestore, mdiDelete } from '@mdi/js';
import type { Backup } from '../../api/backups';
import { backupPhase, backupTime, formatSize, formatTime } from './backups';

// The backups of a user (FP14-F-11); admins see them without actions (FP14-F-12).
defineProps<{ backups: Backup[]; readonly?: boolean }>();
const emit = defineEmits<{ restore: [b: Backup]; delete: [b: Backup] }>();
</script>

<template>
  <v-table density="comfortable" data-testid="backups">
    <thead>
      <tr>
        <th>Workspace</th>
        <th>Time</th>
        <th>Size</th>
        <th>Started by</th>
        <th>State</th>
        <th v-if="!readonly" class="text-right">Actions</th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="b in backups" :key="b.name" :data-testid="`backup-${b.name}`">
        <td>
          {{ b.workspace }}
          <span v-if="!b.workspaceExists" class="text-body-small text-medium-emphasis"
            >(deleted)</span
          >
        </td>
        <td>{{ formatTime(backupTime(b)) }}</td>
        <td>{{ b.phase === 'Completed' ? formatSize(b.size) : '–' }}</td>
        <td>{{ b.trigger === 'manual' ? 'User' : 'Schedule' }}</td>
        <td>
          <v-chip size="small" label :color="backupPhase(b).color" data-testid="backup-phase">{{
            backupPhase(b).label
          }}</v-chip>
          <div v-if="b.message" class="text-body-small">{{ b.message }}</div>
        </td>
        <td v-if="!readonly" class="text-right text-no-wrap">
          <v-btn
            v-if="b.phase === 'Completed'"
            variant="text"
            size="small"
            :prepend-icon="mdiBackupRestore"
            :disabled="b.deleting"
            data-testid="restore-backup"
            @click="emit('restore', b)"
            >Restore</v-btn
          >
          <v-btn
            :icon="mdiDelete"
            variant="text"
            size="small"
            :disabled="b.deleting || b.phase === 'Running'"
            :aria-label="`Delete the backup of ${b.workspace} from ${formatTime(backupTime(b))}`"
            data-testid="delete-backup"
            @click="emit('delete', b)"
          />
        </td>
      </tr>
    </tbody>
  </v-table>
</template>
