<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import type { Role } from '../../api/auth';
import { usersApi, type User } from '../../api/users';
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

watch(open, (value) => {
  if (!value || !props.user) return;
  displayName.value = props.user.displayName ?? '';
  email.value = props.user.email ?? '';
  role.value = props.user.role;
  disabled.value = props.user.disabled;
  error.value = null;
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
  <v-dialog v-model="open" max-width="520">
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
            :items="[
              { title: 'User', value: 'user' },
              { title: 'Admin', value: 'admin' },
            ]"
            :disabled="self"
            :hint="
              self
                ? 'You cannot change your own role.'
                : 'Admins manage users and may open every workspace. Default: User.'
            "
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
