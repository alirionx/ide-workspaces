<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import { useRouter } from 'vue-router';
import { authApi, type OnboardingInfo } from '../api/auth';
import { ApiError } from '../api/client';
import AuthCard from '../components/AuthCard.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
import { goNext } from '../router';
import { useAuthStore } from '../stores/auth';

// First OIDC sign-in: the user confirms or changes the proposed username once (FP4-F-04).
const pattern = /^[a-z][a-z0-9]{1,19}$/;

const auth = useAuthStore();
const router = useRouter();

const info = ref<OnboardingInfo | null>(null);
const username = ref('');
const busy = ref(false);
const loadError = ref<unknown>(null);
const error = ref<unknown>(null);

const expired = computed(
  () => loadError.value instanceof ApiError && loadError.value.status === 401,
);
const who = computed(() => {
  const i = info.value;
  if (i?.displayName && i.email) return `${i.displayName} (${i.email})`;
  return i?.displayName || i?.email || 'a new user';
});
const usernameRule = (v: string) =>
  pattern.test(v) || '2–20 lowercase letters or digits, starting with a letter.';

onMounted(async () => {
  try {
    info.value = await authApi.onboardingInfo();
    username.value = info.value.proposedUsername;
  } catch (e) {
    loadError.value = e;
  }
});

async function submit(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    const result = await authApi.onboard(username.value);
    auth.setMe(result.me);
    await goNext(router, result.next);
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <AuthCard title="Welcome" subtitle="Choose your username">
    <template v-if="expired">
      <v-alert type="warning" variant="tonal" density="compact" class="mb-4">
        The sign-up took too long or was not started; please sign in again.
      </v-alert>
      <v-btn block color="primary" :to="{ name: 'login' }">Sign in</v-btn>
    </template>
    <ErrorAlert v-else-if="loadError" :error="loadError" />
    <v-form v-else-if="info" @submit.prevent="submit">
      <p class="mb-4">
        You signed in as <strong>{{ who }}</strong>. Your username appears in your workspace
        addresses and cannot be changed later.
      </p>
      <v-text-field
        v-model="username"
        label="Username"
        :rules="[usernameRule]"
        :hint="`2–20 lowercase letters or digits, starting with a letter. Default: ${info.proposedUsername}.`"
        persistent-hint
        autofocus
        class="mb-4"
      />
      <ErrorAlert :error="error" class="mb-4" />
      <v-btn
        type="submit"
        block
        color="primary"
        :loading="busy"
        :disabled="usernameRule(username) !== true"
      >
        Continue
      </v-btn>
    </v-form>
    <v-progress-linear v-else indeterminate />
  </AuthCard>
</template>
