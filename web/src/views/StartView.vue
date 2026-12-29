<script setup lang="ts">
import { mdiOpenInNew, mdiPlay } from '@mdi/js';
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import { workspacesApiFor } from '../api/workspaces';
import AuthCard from '../components/AuthCard.vue';
import ErrorAlert from '../components/ErrorAlert.vue';
import { idleInfo } from '../components/workspaces/idle';
import { problem } from '../components/workspaces/phase';
import { startTarget } from '../components/workspaces/start';
import { useAuthStore } from '../stores/auth';
import { useAdminWorkspacesStore, useWorkspacesStore } from '../stores/workspaces';

// The page behind the address of a workspace that is not running (FP7-F-11): it starts the
// workspace on a click, never by itself, follows the start and then opens the requested address in
// this tab. Admins may start the workspace of another user; the server checks every call.
const props = defineProps<{ owner: string; name: string }>();

const route = useRoute();
const auth = useAuthStore();
const own = computed(() => props.owner === auth.me?.username);
const store = own.value ? useWorkspacesStore() : useAdminWorkspacesStore();
const allowed = computed(() => own.value || auth.isAdmin);

const busy = ref(false);
const error = ref<unknown>(null);
// Set once the page has seen the workspace not running, so it opens it only after a start.
const waiting = ref(false);

const ws = computed(() =>
  store.items.find((w) => w.owner === props.owner && w.name === props.name),
);
const target = computed(() => (ws.value ? startTarget(route.query.rd, ws.value) : null));
const running = computed(() => !!ws.value?.running && ws.value.phase === 'Running');
const failed = computed(() => !!ws.value?.running && ws.value.phase === 'Failed');
const title = computed(() => (own.value ? props.name : `${props.owner}/${props.name}`));

onMounted(() => {
  if (allowed.value) store.connect();
});
onBeforeUnmount(() => store.disconnect());

watch(
  [ws, running],
  () => {
    if (!ws.value) return;
    if (!running.value) waiting.value = true;
    else if (waiting.value) open();
  },
  { immediate: true },
);

function open(): void {
  if (target.value) globalThis.location.assign(target.value.url);
}

async function start(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    const api = workspacesApiFor(own.value ? undefined : props.owner);
    store.upsert(await api.update(props.name, { running: true }));
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <AuthCard :title="title" data-testid="start-page">
    <v-alert v-if="!allowed || (store.loaded && !ws)" type="info" variant="tonal">
      There is no such workspace.
    </v-alert>
    <v-progress-linear v-else-if="!ws" indeterminate />

    <template v-else-if="ws.deleting">
      <p class="text-body-medium">This workspace is being deleted.</p>
    </template>

    <template v-else-if="!ws.running">
      <p class="text-body-medium mb-1" data-testid="start-state">
        {{ ws.idle?.stoppedAt ? idleInfo(ws) : 'This workspace is stopped' }}.
      </p>
      <p class="text-body-medium mb-4">Your home directory is kept.</p>
      <v-btn
        color="primary"
        block
        :prepend-icon="mdiPlay"
        :loading="busy"
        data-testid="start"
        @click="start"
      >
        Start
      </v-btn>
    </template>

    <template v-else-if="failed">
      <v-alert type="error" variant="tonal" data-testid="start-failed">
        The workspace does not start{{ problem(ws) ? `: ${problem(ws)}` : '.' }}
      </v-alert>
    </template>

    <template v-else-if="running && !waiting">
      <p class="text-body-medium mb-4">This workspace is running.</p>
      <v-btn color="primary" block :append-icon="mdiOpenInNew" data-testid="open" @click="open">
        Open
      </v-btn>
    </template>

    <template v-else>
      <p class="text-body-medium mb-3" data-testid="start-state">
        {{
          running
            ? 'Opening the workspace…'
            : 'Starting… The workspace opens here as soon as it is ready.'
        }}
      </p>
      <v-progress-linear indeterminate color="primary" />
    </template>

    <v-alert
      v-if="ws && target?.port && !ws.deleting"
      type="info"
      variant="tonal"
      density="compact"
      class="mt-4"
      data-testid="start-port"
    >
      You asked for port {{ target.port }}. A start does not bring its server back, so the editor
      opens: start your server there, then open the port again.
    </v-alert>
    <ErrorAlert :error="error" class="mt-4" />
    <v-btn
      variant="text"
      block
      class="mt-3"
      :to="{ name: own ? 'home' : 'all-workspaces' }"
      data-testid="to-workspaces"
    >
      Go to the workspaces
    </v-btn>
  </AuthCard>
</template>
