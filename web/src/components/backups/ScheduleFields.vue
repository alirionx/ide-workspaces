<script setup lang="ts">
import type { BackupSchedule } from '../../api/workspaces';
import { hourItems, weekdays } from './backups';

// The backup schedule of a workspace (FP14-F-07), in UTC with the local time beside it.
const model = defineModel<BackupSchedule>({ required: true });

const frequencies = [
  { title: 'Off', value: 'off' },
  { title: 'Daily', value: 'daily' },
  { title: 'Weekly', value: 'weekly' },
];
const days = weekdays.map((title, value) => ({ title, value }));
const hours = hourItems();
</script>

<template>
  <v-select
    v-model="model.frequency"
    label="Scheduled backups"
    :items="frequencies"
    hint="A stopped workspace is backed up only if it ran since its last backup. Old scheduled backups are cleaned up; those you start yourself stay. Default: off."
    persistent-hint
    class="mb-3"
    data-testid="field-backup-frequency"
  />
  <v-select
    v-if="model.frequency === 'weekly'"
    v-model="model.weekday"
    label="Day"
    :items="days"
    hint="The day in UTC. Default: Sunday."
    persistent-hint
    class="mb-3"
    data-testid="field-backup-weekday"
  />
  <v-select
    v-if="model.frequency !== 'off'"
    v-model="model.hour"
    label="Hour"
    :items="hours"
    hint="The backup starts at some minute within this hour. Default: 03:00 UTC."
    persistent-hint
    data-testid="field-backup-hour"
  />
</template>
