<script setup lang="ts">
import { mdiMonitorDashboard, mdiThemeLightDark } from '@mdi/js';
import { useTheme } from 'vuetify';
import { useThemeStore } from './stores/theme';

const vuetifyTheme = useTheme();
const themeStore = useThemeStore();

function toggleTheme(): void {
  vuetifyTheme.change(themeStore.toggle());
}
</script>

<template>
  <v-app>
    <v-navigation-drawer permanent width="220">
      <v-list-item class="py-4" title="ide-workspaces" subtitle="Workspaces on Kubernetes" />
      <v-divider />
      <v-list nav density="comfortable">
        <v-list-item :to="{ name: 'home' }" :prepend-icon="mdiMonitorDashboard" title="Home" />
      </v-list>
    </v-navigation-drawer>

    <v-app-bar flat border="b">
      <v-app-bar-title>Workspaces</v-app-bar-title>
      <template #append>
        <v-btn
          :icon="mdiThemeLightDark"
          aria-label="Toggle light and dark theme"
          @click="toggleTheme"
        />
      </template>
    </v-app-bar>

    <v-main>
      <v-container fluid class="pa-6">
        <router-view />
      </v-container>
    </v-main>
  </v-app>
</template>
