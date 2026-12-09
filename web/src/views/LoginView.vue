<script setup lang="ts">
import { mdiLogin } from '@mdi/js';
import { computed, onMounted, ref, useTemplateRef } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { oidcLoginURL } from '../api/auth';
import AuthCard from '../components/AuthCard.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
import { goNext } from '../router';
import { safeNext } from '../router/guard';
import { useAuthStore } from '../stores/auth';

// Sign-in with a local password or the OIDC provider (FP4-F-01, FP4-F-03, FP4-F-13).
const auth = useAuthStore();
const route = useRoute();
const router = useRouter();

const username = ref('');
const password = ref('');
const busy = ref(false);
const error = ref<unknown>(null);

const next = computed(() => safeNext(route.query.next));

// Focus the username once here instead of Vuetify's autofocus, which focuses again 50 ms after the
// field becomes visible: by then the user may be typing the password, which would end up in the
// visible username field.
const usernameField = useTemplateRef<{ focus: () => void }>('usernameField');

onMounted(async () => {
  usernameField.value?.focus();
  try {
    await auth.loadConfig();
  } catch (e) {
    error.value = e;
  }
});

async function submit(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    const me = await auth.login(username.value, password.value);
    if (me.mustChangePassword) {
      await router.replace({ name: 'change-password', query: { next: next.value } });
    } else {
      await goNext(router, next.value);
    }
  } catch (e) {
    error.value = e;
    password.value = '';
  } finally {
    busy.value = false;
  }
}

function signInWithOIDC(): void {
  globalThis.location.assign(oidcLoginURL(next.value));
}
</script>

<template>
  <AuthCard title="Sign in" subtitle="ide-workspaces">
    <v-btn
      v-if="auth.config.oidc"
      block
      size="large"
      color="primary"
      :prepend-icon="mdiLogin"
      data-testid="oidc-login"
      @click="signInWithOIDC"
    >
      Sign in with {{ auth.config.oidcName || 'single sign-on' }}
    </v-btn>
    <div v-if="auth.config.oidc" class="text-center text-medium-emphasis my-4">
      or with a local account
    </div>

    <v-form @submit.prevent="submit">
      <v-text-field
        ref="usernameField"
        v-model="username"
        label="Username"
        hint="Your username, e.g. alice; it is not case-sensitive."
        persistent-hint
        autocomplete="username"
        class="mb-3"
      />
      <v-text-field
        v-model="password"
        label="Password"
        type="password"
        hint="Your password; at least 12 characters."
        persistent-hint
        autocomplete="current-password"
        class="mb-4"
      />
      <ErrorAlert :error="error" class="mb-4" />
      <v-btn
        type="submit"
        block
        :variant="auth.config.oidc ? 'tonal' : 'flat'"
        :color="auth.config.oidc ? undefined : 'primary'"
        :loading="busy"
        :disabled="!username || !password"
      >
        Sign in
      </v-btn>
    </v-form>
  </AuthCard>
</template>
