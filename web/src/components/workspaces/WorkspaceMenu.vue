<script setup lang="ts">
import {
  mdiApplicationCogOutline,
  mdiArrowUpBoldCircleOutline,
  mdiCloudClockOutline,
  mdiCloudUploadOutline,
  mdiCodeBraces,
  mdiCog,
  mdiDelete,
  mdiDotsVertical,
  mdiLanConnect,
  mdiRestart,
  mdiStethoscope,
  mdiSwapHorizontal,
} from '@mdi/js';
import type { Workspace } from '../../api/workspaces';
import type { ChangeMode } from './ChangeWorkspaceDialog.vue';

// The further actions of a workspace, on its card (FP5-F-04 to FP5-F-09, FP5-F-11) and in the
// admins' table (FP8-F-03). Backups are offered to the owner only (FP14-F-12).
defineProps<{ workspace: Workspace; size?: string; backups?: boolean }>();
const emit = defineEmits<{
  port: [];
  restart: [];
  change: [mode: ChangeMode];
  backup: [];
  diagnostics: [];
  yaml: [];
  delete: [];
}>();
</script>

<template>
  <v-menu>
    <template #activator="{ props: menu }">
      <v-btn
        v-bind="menu"
        :icon="mdiDotsVertical"
        variant="text"
        :size="size"
        :aria-label="`More actions for ${workspace.name}`"
        data-testid="more"
      />
    </template>
    <v-list density="compact">
      <v-list-item
        :prepend-icon="mdiLanConnect"
        title="Open port"
        :disabled="workspace.phase !== 'Running' || workspace.deleting"
        data-testid="menu-port"
        @click="emit('port')"
      />
      <v-list-item
        :prepend-icon="mdiRestart"
        title="Restart"
        :disabled="!workspace.running || workspace.deleting"
        @click="emit('restart')"
      />
      <v-list-item
        :prepend-icon="mdiApplicationCogOutline"
        title="Change resources"
        :disabled="workspace.deleting"
        @click="emit('change', 'resources')"
      />
      <v-list-item
        v-if="workspace.updateAvailable"
        :prepend-icon="mdiArrowUpBoldCircleOutline"
        title="Update from the template"
        :disabled="workspace.deleting"
        @click="emit('change', 'image')"
      />
      <v-list-item
        :prepend-icon="mdiSwapHorizontal"
        title="Switch the template"
        :disabled="workspace.deleting"
        @click="emit('change', 'template')"
      />
      <v-list-item
        :prepend-icon="mdiCog"
        title="Settings"
        :disabled="workspace.deleting"
        @click="emit('change', 'settings')"
      />
      <template v-if="backups">
        <v-divider />
        <v-list-item
          :prepend-icon="mdiCloudUploadOutline"
          title="Back up now"
          :disabled="workspace.deleting || workspace.backup?.active"
          data-testid="backup-now"
          @click="emit('backup')"
        />
        <v-list-item
          :prepend-icon="mdiCloudClockOutline"
          title="Backup schedule"
          :disabled="workspace.deleting"
          data-testid="backup-schedule"
          @click="emit('change', 'backup')"
        />
      </template>
      <v-divider />
      <v-list-item
        :prepend-icon="mdiStethoscope"
        title="Diagnostics"
        @click="emit('diagnostics')"
      />
      <v-list-item :prepend-icon="mdiCodeBraces" title="YAML" @click="emit('yaml')" />
      <v-divider />
      <v-list-item
        :prepend-icon="mdiDelete"
        title="Delete"
        base-color="error"
        :disabled="workspace.deleting"
        @click="emit('delete')"
      />
    </v-list>
  </v-menu>
</template>
