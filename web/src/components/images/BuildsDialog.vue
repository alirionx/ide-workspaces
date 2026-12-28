<script setup lang="ts">
import { mdiOpenInNew, mdiRefresh } from '@mdi/js';
import { onBeforeUnmount, ref, watch } from 'vue';
import { imagesApi, type Builds } from '../../api/images';
import ErrorAlert from '../ErrorAlert.vue';
import { buildColor, buildLabel, buildRunning, shortSHA } from './images';
import { BuildPoller } from './poller';

// The recent builds of an image with a rebuild button (FP11-F-05). The list refreshes while a
// build runs; a rebuild repeats a failed build of the current version, which the workflow refuses
// once the version is in the registry.
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ repo: string; image: string }>();
const emit = defineEmits<{ builds: [image: string, builds: Builds] }>();

const builds = ref<Builds | null>(null);
const loading = ref(false);
const starting = ref(false);
const error = ref<unknown>(null);
const started = ref(false);
let poller: BuildPoller | undefined;

function update(image: string, b: Builds): void {
  if (image !== props.image) return;
  builds.value = b;
  emit('builds', image, b);
}

function stopPolling(): void {
  poller?.stop();
  poller = undefined;
}

watch(open, async (value) => {
  stopPolling();
  if (!value) return;
  const image = props.image;
  poller = new BuildPoller((i) => imagesApi.builds(props.repo, i), update);
  builds.value = null;
  error.value = null;
  started.value = false;
  loading.value = true;
  try {
    const b = await imagesApi.builds(props.repo, image);
    update(image, b);
    poller?.track(image, b.running);
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
});
onBeforeUnmount(stopPolling);

async function rebuild(): Promise<void> {
  starting.value = true;
  error.value = null;
  try {
    await imagesApi.rebuild(props.repo, props.image);
    started.value = true;
    poller?.track(props.image, builds.value?.running ?? false, true);
  } catch (e) {
    error.value = e;
  } finally {
    starting.value = false;
  }
}

function when(iso?: string): string {
  return iso ? new Date(iso).toLocaleString() : '';
}
</script>

<template>
  <v-dialog v-model="open" max-width="760" scrollable>
    <v-card :title="`Builds of ${image}`" data-testid="builds-dialog">
      <v-card-text>
        <v-progress-linear v-if="loading" indeterminate class="mb-3" />
        <v-alert
          v-if="started"
          type="info"
          variant="tonal"
          density="compact"
          class="mb-3"
          data-testid="rebuild-started"
        >
          Rebuild started; it appears here once the CI picks it up.
        </v-alert>
        <p v-if="builds && builds.builds.length === 0" class="text-body-medium">
          No builds yet. Saving an image starts one.
        </p>
        <v-table v-if="builds && builds.builds.length" density="compact" data-testid="builds">
          <thead>
            <tr>
              <th>Run</th>
              <th>Status</th>
              <th>Trigger</th>
              <th>Commit</th>
              <th>Started</th>
              <th />
            </tr>
          </thead>
          <tbody>
            <tr v-for="b in builds.builds" :key="b.id">
              <td>#{{ b.number }}</td>
              <td>
                <v-chip size="small" label :color="buildColor(b.state)">
                  <v-progress-circular
                    v-if="buildRunning(b.state)"
                    indeterminate
                    size="12"
                    width="2"
                    class="mr-1"
                  />
                  {{ buildLabel(b) }}
                </v-chip>
              </td>
              <td :title="b.title">{{ b.event === 'workflow_dispatch' ? 'Rebuild' : 'Push' }}</td>
              <td>
                <code>{{ shortSHA(b.commit) }}</code>
              </td>
              <td>{{ when(b.created) }}</td>
              <td class="text-end">
                <v-btn
                  :href="b.url"
                  target="_blank"
                  rel="noopener"
                  :icon="mdiOpenInNew"
                  variant="text"
                  size="small"
                  :aria-label="`Open run ${b.number}`"
                />
              </td>
            </tr>
          </tbody>
        </v-table>
        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-btn
          :prepend-icon="mdiRefresh"
          variant="text"
          :loading="starting"
          :disabled="builds?.running"
          data-testid="rebuild"
          @click="rebuild"
        >
          Rebuild
        </v-btn>
        <span class="text-body-small text-medium-emphasis">
          Repeats a failed build of the current version; a built version is never rebuilt.
        </span>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Close</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
