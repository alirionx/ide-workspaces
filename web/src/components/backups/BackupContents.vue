<template>
  <v-alert type="info" variant="tonal" density="compact" data-testid="backup-contents">
    A backup holds the home directory, except <code>~/.cache</code> and Docker's data in
    <code>~/.local/share/docker</code>:
    <strong>Docker images, containers and volumes are not backed up</strong>. Export databases that
    run in Docker volumes into your home first. Files that change during a backup may be saved
    half-written; stop the workspace for an exact copy.
  </v-alert>
</template>
