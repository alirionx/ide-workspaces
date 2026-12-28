<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from 'vue';
import { workspacesApiFor, type Workspace, type YamlDocument } from '../../api/workspaces';
import ErrorAlert from '../ErrorAlert.vue';

const CodeView = defineAsyncComponent(() => import('../CodeView.vue'));

// Read-only YAML of the Workspace, its home volume and its pods (FP5-F-11, ADR-0013).
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ workspace: Workspace | null; owner?: string }>();

const docs = ref<YamlDocument[]>([]);
const tab = ref(0);
const error = ref<unknown>(null);
const current = computed(() => docs.value[tab.value]);

watch(open, async (value) => {
  if (!value || !props.workspace) return;
  docs.value = [];
  tab.value = 0;
  error.value = null;
  try {
    docs.value = await workspacesApiFor(props.owner).yaml(props.workspace.name);
  } catch (e) {
    error.value = e;
  }
});
</script>

<template>
  <v-dialog v-model="open" max-width="1000" scrollable>
    <v-card v-if="workspace" :title="`YAML: ${workspace.name}`" data-testid="yaml-dialog">
      <v-card-text>
        <ErrorAlert :error="error" class="mb-3" />
        <v-tabs v-model="tab" density="compact" class="mb-3">
          <v-tab v-for="(d, i) in docs" :key="d.kind + d.name" :value="i">
            {{ d.kind }} <span class="text-body-small ml-1">{{ d.name }}</span>
          </v-tab>
        </v-tabs>
        <CodeView v-if="current" :value="current.yaml" height="520px" />
        <p class="text-body-small mt-2">
          Deployment, Service and HTTPRoute of the workspace are managed by the operator and not
          shown here.
        </p>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Close</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
