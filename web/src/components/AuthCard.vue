<script setup lang="ts">
// The frame of the pages shown without the app's navigation: sign-in, onboarding, password change.
defineProps<{ title: string; subtitle?: string }>();
</script>

<template>
  <div class="d-flex justify-center pt-12">
    <v-card width="420" variant="outlined" class="pa-2">
      <v-card-item>
        <v-card-title class="text-h6">{{ title }}</v-card-title>
        <v-card-subtitle v-if="subtitle">{{ subtitle }}</v-card-subtitle>
      </v-card-item>
      <v-card-text>
        <slot />
      </v-card-text>
    </v-card>
  </div>
</template>
