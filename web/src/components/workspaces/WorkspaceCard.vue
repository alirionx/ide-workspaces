<script setup lang="ts">
import {
  mdiApplicationCogOutline,
  mdiArrowUpBoldCircleOutline,
  mdiCodeBraces,
  mdiCog,
  mdiDelete,
  mdiDotsVertical,
  mdiOpenInNew,
  mdiPlay,
  mdiRestart,
  mdiStethoscope,
  mdiStop,
  mdiSwapHorizontal,
} from '@mdi/js';
import { computed } from 'vue';
import type { Workspace } from '../../api/workspaces';
import { phaseInfo, problem, shortImage } from './phase';
import type { ChangeMode } from './ChangeWorkspaceDialog.vue';

// One workspace on the dashboard (FP5-F-02) with its actions (FP5-F-04 to FP5-F-09, FP5-F-11).
const props = defineProps<{ workspace: Workspace; templateName?: string; busy?: boolean }>();
const emit = defineEmits<{
  start: [];
  stop: [];
  restart: [];
  change: [mode: ChangeMode];
  diagnostics: [];
  yaml: [];
  delete: [];
}>();

const phase = computed(() => phaseInfo(props.workspace));
const hint = computed(() => problem(props.workspace));
const canOpen = computed(() => props.workspace.phase === 'Running' && !props.workspace.deleting);
</script>

<template>
  <v-card variant="outlined" :data-testid="`workspace-${workspace.name}`">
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
      <div class="text-body-2">
        <div>
          Template: <strong>{{ templateName || workspace.template }}</strong>
        </div>
        <div>
          Image: <code :title="workspace.image">{{ shortImage(workspace.image) }}</code>
        </div>
        <div>
          {{ workspace.resources.cpu }} CPU · {{ workspace.resources.memory }} memory ·
          {{ workspace.resources.storage }} storage
        </div>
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
      <v-menu>
        <template #activator="{ props: menu }">
          <v-btn
            v-bind="menu"
            :icon="mdiDotsVertical"
            variant="text"
            :aria-label="`More actions for ${workspace.name}`"
            data-testid="more"
          />
        </template>
        <v-list density="compact">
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
            title="Update the image"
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
    </v-card-actions>
  </v-card>
</template>
