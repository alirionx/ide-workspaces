<script setup lang="ts">
import { computed, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import AuthCard from '../components/AuthCard.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
import { goNext } from '../router';
import { useAuthStore } from '../stores/auth';

// Change of the own password (FP4-F-01); forced after the first sign-in of the initial admin and
// after a reset by an admin (FP4-F-02, FP4-F-12). It ends all other sessions.
const minLength = 12;

const auth = useAuthStore();
const route = useRoute();
const router = useRouter();

const current = ref('');
const password = ref('');
const repeat = ref('');
const busy = ref(false);
const error = ref<unknown>(null);

const forced = computed(() => auth.me?.mustChangePassword ?? false);
const local = computed(() => auth.me?.authType === 'local');
const rules = {
  length: (v: string) => v.length >= minLength || `At least ${minLength} characters.`,
  differs: (v: string) => v !== current.value || 'Must differ from the current password.',
  same: (v: string) => v === password.value || 'The passwords do not match.',
};
const valid = computed(
  () =>
    current.value !== '' &&
    rules.length(password.value) === true &&
    rules.differs(password.value) === true &&
    rules.same(repeat.value) === true,
);

async function submit(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    await auth.changePassword(current.value, password.value);
    await goNext(router, route.query.next);
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <AuthCard
    title="Change password"
    :subtitle="forced ? 'Choose a new password before you continue.' : auth.me?.username"
  >
    <v-alert v-if="!local" type="info" variant="tonal" density="compact">
      You sign in through the identity provider; change your password there.
    </v-alert>
    <v-form v-else @submit.prevent="submit">
      <input type="text" :value="auth.me?.username" autocomplete="username" hidden readonly />
      <v-text-field
        v-model="current"
        label="Current password"
        type="password"
        hint="The password you signed in with."
        persistent-hint
        autocomplete="current-password"
        autofocus
        class="mb-3"
      />
      <v-text-field
        v-model="password"
        label="New password"
        type="password"
        :rules="[rules.length, rules.differs]"
        :hint="`At least ${minLength} characters; a passphrase of several words is easy to remember.`"
        persistent-hint
        autocomplete="new-password"
        class="mb-3"
      />
      <v-text-field
        v-model="repeat"
        label="Repeat the new password"
        type="password"
        :rules="[rules.same]"
        hint="The same password again."
        persistent-hint
        autocomplete="new-password"
        class="mb-4"
      />
      <v-alert type="info" variant="tonal" density="compact" class="mb-4">
        Changing the password signs you out on all other devices and closes open workspace sessions.
      </v-alert>
      <ErrorAlert :error="error" class="mb-4" />
      <div class="d-flex ga-2">
        <v-btn v-if="!forced" variant="text" @click="router.back()">Cancel</v-btn>
        <v-spacer />
        <v-btn type="submit" color="primary" :loading="busy" :disabled="!valid">
          Change password
        </v-btn>
      </div>
    </v-form>
  </AuthCard>
</template>
