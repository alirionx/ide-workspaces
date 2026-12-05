<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { usersApi, type User } from '../../api/users';
import ErrorAlert from '../ErrorAlert.vue';

// Sets a new password for a local user, who must change it at the next sign-in (FP4-F-12).
const props = defineProps<{ user: User | null }>();
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ saved: [user: User] }>();

const minLength = 12;
const password = ref('');
const busy = ref(false);
const error = ref<unknown>(null);

const rule = (v: string) => v.length >= minLength || `At least ${minLength} characters.`;
const valid = computed(() => rule(password.value) === true);

watch(open, (value) => {
  if (!value) return;
  password.value = '';
  error.value = null;
});

async function submit(): Promise<void> {
  if (!props.user) return;
  busy.value = true;
  error.value = null;
  try {
    emit('saved', await usersApi.resetPassword(props.user.username, password.value));
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="480">
    <v-card v-if="user" :title="`Reset the password of ${user.username}`">
      <v-form @submit.prevent="submit">
        <v-card-text>
          <v-text-field
            v-model="password"
            label="New password"
            type="password"
            :rules="[rule]"
            :hint="`At least ${minLength} characters; ${user.username} must change it at the next sign-in. No default.`"
            persistent-hint
            autocomplete="new-password"
            autofocus
            class="mb-3"
          />
          <v-alert type="info" variant="tonal" density="compact" class="mb-3">
            {{ user.username }} is signed out everywhere.
          </v-alert>
          <ErrorAlert :error="error" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="open = false">Cancel</v-btn>
          <v-btn type="submit" color="primary" :loading="busy" :disabled="!valid">Reset</v-btn>
        </v-card-actions>
      </v-form>
    </v-card>
  </v-dialog>
</template>
