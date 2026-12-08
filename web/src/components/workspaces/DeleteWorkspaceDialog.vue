<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { workspacesApiFor, type Workspace } from '../../api/workspaces';
import ErrorAlert from '../ErrorAlert.vue';

// Deletes a workspace; its home volume is kept unless "also delete data" is chosen, which needs the
// name typed in (FP5-F-09, hard rule 8).
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ workspace: Workspace | null; owner?: string }>();
const emit = defineEmits<{ deleted: [name: string, deleteData: boolean] }>();

const deleteData = ref(false);
const confirmName = ref('');
const busy = ref(false);
const error = ref<unknown>(null);

const confirmed = computed(() => !deleteData.value || confirmName.value === props.workspace?.name);

watch(open, (value) => {
  if (!value) return;
  deleteData.value = false;
  confirmName.value = '';
  error.value = null;
});

async function remove(): Promise<void> {
  if (!props.workspace) return;
  busy.value = true;
  error.value = null;
  try {
    await workspacesApiFor(props.owner).remove(props.workspace.name, deleteData.value);
    emit('deleted', props.workspace.name, deleteData.value);
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="520">
    <v-card v-if="workspace" :title="`Delete ${workspace.name}?`" data-testid="delete-dialog">
      <v-card-text>
        <p class="mb-3">
          The workspace stops and is removed. Its home volume is kept and listed under retained
          volumes, so a new workspace of the same name can reuse it.
        </p>
        <v-checkbox
          v-model="deleteData"
          label="Also delete data"
          hint="Deletes the home volume with all files for good. Default: off."
          persistent-hint
          color="error"
          data-testid="delete-data"
        />
        <v-text-field
          v-if="deleteData"
          v-model="confirmName"
          :label="`Type ${workspace.name} to confirm`"
          hint="The files cannot be restored."
          persistent-hint
          autocomplete="off"
          class="mt-3"
          data-testid="confirm-name"
        />
        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          color="error"
          :loading="busy"
          :disabled="!confirmed"
          data-testid="confirm-delete"
          @click="remove"
        >
          {{ deleteData ? 'Delete with data' : 'Delete' }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
