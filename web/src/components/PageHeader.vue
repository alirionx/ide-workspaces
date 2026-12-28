<script setup lang="ts">
// The title row of a page: title and subtitle on the left, actions on the right.
defineProps<{ title: string; subtitle?: string }>();
</script>

<template>
  <div class="d-flex align-center flex-wrap ga-3 mb-6">
    <slot name="prepend" />
    <div>
      <div class="d-flex align-center ga-3">
        <h1 class="page-title">{{ title }}</h1>
        <slot name="append" />
      </div>
      <p v-if="subtitle" class="text-body-medium text-medium-emphasis mt-1">{{ subtitle }}</p>
    </div>
    <v-spacer />
    <slot />
  </div>
</template>
