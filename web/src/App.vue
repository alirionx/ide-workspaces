<script setup lang="ts">
import {
  mdiAccountCircle,
  mdiAccountCog,
  mdiAccountGroup,
  mdiCloudUploadOutline,
  mdiCogOutline,
  mdiKeyVariant,
  mdiLogout,
  mdiLogoutVariant,
  mdiMonitorDashboard,
  mdiPackageVariantClosed,
  mdiShapeOutline,
  mdiThemeLightDark,
  mdiViewList,
} from '@mdi/js';
import { computed, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useTheme } from 'vuetify';
import AppLogo from './components/AppLogo.vue';
import BackendStatus from './components/BackendStatus.vue';
import ErrorAlert from './components/ErrorAlert.vue';
import { roleTitle } from './components/users/roles';
import { useAuthStore } from './stores/auth';
import { useThemeStore } from './stores/theme';

const vuetifyTheme = useTheme();
const themeStore = useThemeStore();
const auth = useAuthStore();
const route = useRoute();
const router = useRouter();

// Sign-in, onboarding and the forced password change show no navigation.
const bare = computed(() => !auth.me || route.meta.public === true || auth.me.mustChangePassword);

const signOutError = ref<unknown>(null);
const confirmEverywhere = ref(false);

function toggleTheme(): void {
  vuetifyTheme.change(themeStore.toggle());
}

async function signOut(everywhere: boolean): Promise<void> {
  signOutError.value = null;
  try {
    if (everywhere) await auth.logoutEverywhere();
    else await auth.logout();
    confirmEverywhere.value = false;
    await router.push({ name: 'login' });
  } catch (e) {
    signOutError.value = e;
  }
}
</script>

<template>
  <v-app>
    <v-navigation-drawer v-if="!bare" permanent width="248" border="0" class="sidebar">
      <router-link :to="{ name: 'home' }" class="brand d-flex align-center ga-3 px-5 py-6">
        <AppLogo />
        <div>
          <div class="brand-title">ide-workspaces</div>
          <div class="brand-subtitle">Workspaces on Kubernetes</div>
        </div>
      </router-link>
      <v-list nav density="compact" class="px-3">
        <v-list-item
          :to="{ name: 'home' }"
          :prepend-icon="mdiMonitorDashboard"
          title="Workspaces"
          exact
        />
        <v-list-item
          :to="{ name: 'backups' }"
          :prepend-icon="mdiCloudUploadOutline"
          title="Backups"
          data-testid="nav-backups"
        />
        <v-list-subheader v-if="auth.canManageImages" class="nav-heading mt-3">
          Administration
        </v-list-subheader>
        <v-list-item
          v-if="auth.isAdmin"
          :to="{ name: 'all-workspaces' }"
          :prepend-icon="mdiViewList"
          title="All workspaces"
        />
        <v-list-item
          v-if="auth.isAdmin"
          :to="{ name: 'templates' }"
          :prepend-icon="mdiShapeOutline"
          title="Templates"
        />
        <v-list-item
          v-if="auth.canManageImages"
          :to="{ name: 'image-repos' }"
          :prepend-icon="mdiPackageVariantClosed"
          title="Images"
          data-testid="nav-images"
        />
        <v-list-item
          v-if="auth.isAdmin"
          :to="{ name: 'users' }"
          :prepend-icon="mdiAccountGroup"
          title="Users"
        />
        <v-list-item
          v-if="auth.isAdmin"
          :to="{ name: 'settings' }"
          :prepend-icon="mdiCogOutline"
          title="Settings"
          data-testid="nav-settings"
        />
      </v-list>
      <template #append>
        <BackendStatus />
      </template>
    </v-navigation-drawer>

    <v-app-bar flat border="b" density="comfortable" class="topbar">
      <v-app-bar-title v-if="bare">ide-workspaces</v-app-bar-title>
      <template #append>
        <v-btn
          :icon="mdiThemeLightDark"
          aria-label="Toggle light and dark theme"
          @click="toggleTheme"
        />
        <v-menu v-if="auth.me && !bare">
          <template #activator="{ props }">
            <v-btn v-bind="props" :prepend-icon="mdiAccountCircle" data-testid="user-menu">
              {{ auth.me.username }}
            </v-btn>
          </template>
          <v-list density="compact" min-width="240">
            <v-list-item
              :title="auth.me.displayName || auth.me.username"
              :subtitle="auth.me.email || roleTitle(auth.me.role)"
            />
            <v-divider />
            <v-list-item
              :prepend-icon="mdiAccountCog"
              title="Account"
              :to="{ name: 'account' }"
              data-testid="nav-account"
            />
            <v-list-item
              v-if="auth.me.authType === 'local'"
              :prepend-icon="mdiKeyVariant"
              title="Change password"
              :to="{ name: 'change-password' }"
            />
            <v-list-item :prepend-icon="mdiLogout" title="Sign out" @click="signOut(false)" />
            <v-list-item
              :prepend-icon="mdiLogoutVariant"
              title="Sign out everywhere"
              subtitle="All browsers and open workspaces"
              @click="confirmEverywhere = true"
            />
          </v-list>
        </v-menu>
      </template>
    </v-app-bar>

    <v-main>
      <v-container fluid class="pa-6">
        <ErrorAlert :error="signOutError" class="mb-4" />
        <router-view />
      </v-container>
    </v-main>

    <v-dialog v-model="confirmEverywhere" max-width="440">
      <v-card title="Sign out everywhere?">
        <v-card-text>
          This ends your sessions in every browser and closes access to open workspaces; you sign in
          again afterwards.
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="confirmEverywhere = false">Cancel</v-btn>
          <v-btn color="primary" @click="signOut(true)">Sign out everywhere</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </v-app>
</template>

<style scoped>
.sidebar,
.topbar {
  background: rgb(var(--v-theme-background));
}
.brand {
  color: inherit;
  text-decoration: none;
}
.brand-title {
  font-size: 1.15rem;
  font-weight: 800;
  line-height: 1.1;
}
.brand-subtitle {
  font-size: 0.6875rem;
  opacity: 0.75;
  white-space: nowrap;
}
.nav-heading {
  font-size: 0.7rem;
  font-weight: 600;
  letter-spacing: 0.08em;
  text-transform: uppercase;
}
.sidebar :deep(.v-list-item__spacer) {
  width: 14px;
}
.sidebar :deep(.v-list-item--active) {
  background: rgb(var(--v-theme-nav-active));
}
.sidebar :deep(.v-list-item--active .v-list-item__overlay) {
  opacity: 0;
}
.sidebar :deep(.v-list-item--active .v-icon) {
  color: rgb(var(--v-theme-primary));
}
</style>
