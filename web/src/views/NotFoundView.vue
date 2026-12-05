<template>
  <v-empty-state headline="Not found" text="This page does not exist.">
    <template #actions>
      <v-btn color="primary" :to="{ name: 'home' }">Go to the start page</v-btn>
    </template>
  </v-empty-state>
</template>
