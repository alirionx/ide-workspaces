<script setup lang="ts">
import { mdiArrowUpBoldCircleOutline, mdiOpenInNew, mdiPlay, mdiStop } from '@mdi/js';
import { computed } from 'vue';
import type { Workspace } from '../../api/workspaces';
import { backupInfo } from '../backups/backups';
import { idleInfo } from './idle';
import { dockerLabel, phaseInfo, problem, shortImage } from './phase';
import type { ChangeMode } from './ChangeWorkspaceDialog.vue';
import WorkspaceMenu from './WorkspaceMenu.vue';

// One workspace on the dashboard (FP5-F-02) with its actions (FP5-F-04 to FP5-F-09, FP5-F-11).
const props = defineProps<{
  workspace: Workspace;
  templateName?: string;
  busy?: boolean;
  // Why a limit refused the last start or restart (FP9-F-14).
  refused?: string;
}>();
const emit = defineEmits<{
  start: [];
  stop: [];
  port: [];
  restart: [];
  change: [mode: ChangeMode];
  backup: [];
  diagnostics: [];
  yaml: [];
  delete: [];
}>();

const phase = computed(() => phaseInfo(props.workspace));
const hint = computed(() => problem(props.workspace));
const canOpen = computed(() => props.workspace.phase === 'Running' && !props.workspace.deleting);
</script>

<template>
  <v-card :data-testid="`workspace-${workspace.name}`">
    <v-card-item>
      <v-card-title class="d-flex align-center ga-2">
        {{ workspace.name }}
        <v-chip size="small" label :color="phase.color" data-testid="phase">{{
          phase.label
        }}</v-chip>
        <v-chip
          v-if="workspace.updateAvailable && !workspace.deleting"
          size="small"
          label
          color="primary"
          variant="tonal"
          :prepend-icon="mdiArrowUpBoldCircleOutline"
          data-testid="update-badge"
          @click="emit('change', 'image')"
        >
          Update available
        </v-chip>
      </v-card-title>
      <v-card-subtitle>{{ workspace.host }}</v-card-subtitle>
    </v-card-item>

    <v-card-text>
      <div class="text-body-medium">
        <div>
          Template: <strong>{{ templateName || workspace.template }}</strong>
          <v-chip
            v-if="workspace.templateDeprecated"
            size="x-small"
            label
            color="warning"
            variant="tonal"
            class="ml-1"
            title="Not offered for new workspaces; switch to another template when convenient."
            data-testid="template-deprecated"
          >
            deprecated
          </v-chip>
        </div>
        <div>
          Image: <code :title="workspace.image">{{ shortImage(workspace.image) }}</code>
        </div>
        <div>
          {{ workspace.resources.cpu }} CPU · {{ workspace.resources.memory }} memory ·
          {{ workspace.resources.storage }} storage
        </div>
        <div v-if="workspace.docker" data-testid="docker">{{ dockerLabel(workspace.docker) }}</div>
        <div v-if="backupInfo(workspace)" data-testid="backup-info">
          {{ backupInfo(workspace) }}
        </div>
        <div v-if="idleInfo(workspace)" data-testid="idle-info">{{ idleInfo(workspace) }}</div>
      </div>
      <v-alert
        v-if="hint"
        type="warning"
        variant="tonal"
        density="compact"
        class="mt-3"
        data-testid="problem"
      >
        {{ hint }}
      </v-alert>
      <v-alert
        v-if="refused"
        type="warning"
        variant="tonal"
        density="compact"
        class="mt-3"
        data-testid="refused"
      >
        {{ refused }}
      </v-alert>
      <v-alert
        v-if="workspace.idle?.message"
        type="info"
        variant="tonal"
        density="compact"
        class="mt-3"
        data-testid="idle-unknown"
      >
        {{ workspace.idle.message }}
      </v-alert>
      <v-alert
        v-if="workspace.backup?.lastFailureAt"
        type="warning"
        variant="tonal"
        density="compact"
        class="mt-3"
        data-testid="backup-failed"
      >
        The backup of {{ new Date(workspace.backup.lastFailureAt).toLocaleString() }} failed:
        {{ workspace.backup.lastFailureMessage }}
      </v-alert>
    </v-card-text>

    <v-card-actions>
      <v-btn
        color="primary"
        variant="flat"
        :href="workspace.url"
        target="_blank"
        rel="noopener"
        :disabled="!canOpen"
        :append-icon="mdiOpenInNew"
        data-testid="open"
      >
        Open
      </v-btn>
      <v-btn
        v-if="!workspace.running"
        :prepend-icon="mdiPlay"
        :loading="busy"
        :disabled="workspace.deleting"
        data-testid="start"
        @click="emit('start')"
      >
        Start
      </v-btn>
      <v-btn
        v-else
        :prepend-icon="mdiStop"
        :loading="busy"
        :disabled="workspace.deleting"
        data-testid="stop"
        @click="emit('stop')"
      >
        Stop
      </v-btn>
      <v-spacer />
      <WorkspaceMenu
        :workspace="workspace"
        backups
        @backup="emit('backup')"
        @port="emit('port')"
        @restart="emit('restart')"
        @change="(mode) => emit('change', mode)"
        @diagnostics="emit('diagnostics')"
        @yaml="emit('yaml')"
        @delete="emit('delete')"
      />
    </v-card-actions>
  </v-card>
</template>
