<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import type { Role } from '../../api/auth';
import { usersApi, type User } from '../../api/users';
import ErrorAlert from '../ErrorAlert.vue';

// Creates a local user with an initial password, which the user must change at the first sign-in
// (FP4-F-12).
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ created: [user: User] }>();

const minLength = 12;
const usernamePattern = /^[a-z][a-z0-9]{1,19}$/;

const username = ref('');
const displayName = ref('');
const email = ref('');
const role = ref<Role>('user');
const password = ref('');
const busy = ref(false);
const error = ref<unknown>(null);

const rules = {
  username: (v: string) =>
    usernamePattern.test(v) || '2–20 lowercase letters or digits, starting with a letter.',
  password: (v: string) => v.length >= minLength || `At least ${minLength} characters.`,
};
const valid = computed(
  () => rules.username(username.value) === true && rules.password(password.value) === true,
);

watch(open, (value) => {
  if (!value) return;
  username.value = displayName.value = email.value = password.value = '';
  role.value = 'user';
  error.value = null;
});

async function submit(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    const user = await usersApi.create({
      username: username.value,
      displayName: displayName.value,
      email: email.value,
      role: role.value,
      password: password.value,
    });
    emit('created', user);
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
    <v-card title="New local user">
      <v-form @submit.prevent="submit">
        <v-card-text>
          <v-text-field
            v-model="username"
            label="Username"
            :rules="[rules.username]"
            hint="2–20 lowercase letters or digits, starting with a letter; cannot be changed later. No default."
            persistent-hint
            autocomplete="off"
            autofocus
            class="mb-3"
          />
          <v-text-field
            v-model="displayName"
            label="Display name"
            hint="Shown in the app, e.g. Alice Example. Default: empty."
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
            hint="Admins manage users and may open every workspace. Default: User."
            persistent-hint
            class="mb-3"
          />
          <v-text-field
            v-model="password"
            label="Initial password"
            type="password"
            :rules="[rules.password]"
            :hint="`At least ${minLength} characters; the user must change it at the first sign-in. No default.`"
            persistent-hint
            autocomplete="new-password"
            class="mb-3"
          />
          <ErrorAlert :error="error" />
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="open = false">Cancel</v-btn>
          <v-btn type="submit" color="primary" :loading="busy" :disabled="!valid">Create</v-btn>
        </v-card-actions>
      </v-form>
    </v-card>
  </v-dialog>
</template>
