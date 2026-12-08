import { defineStore } from 'pinia';
import { computed, ref } from 'vue';
import { getJSON, reportUnauthorized } from '../api/client';
import {
  adminEventsPath,
  eventsPath,
  workspacesApi,
  type Template,
  type Volume,
  type Workspace,
} from '../api/workspaces';

// The part of EventSource the store uses; tests pass a fake (jsdom has no EventSource).
export interface EventStream {
  readonly readyState: number;
  onerror: ((ev: Event) => unknown) | null;
  addEventListener(type: string, listener: (ev: MessageEvent<string>) => void): void;
  close(): void;
}

const CLOSED = 2;
let createStream = (url: string): EventStream => new EventSource(url, { withCredentials: true });

export function setEventStreamFactory(factory: (url: string) => EventStream): void {
  createStream = factory;
}

// Waits before a new stream after the server refused one, growing up to the maximum.
const retryDelays = [1000, 3000, 10000, 30000];

export type StreamState = 'connecting' | 'live' | 'reconnecting';

// Orders workspaces by owner and name, as the server does.
function byOwnerAndName(a: Workspace, b: Workspace): number {
  return a.owner.localeCompare(b.owner) || a.name.localeCompare(b.name);
}

// A list of workspaces kept current through an event stream of the server (FP5-F-10, NF-13): a
// snapshot on every (re)connect, then single changes. Workspaces are told apart by owner and name.
function defineWorkspacesStore(id: string, path: string, reloadVolumesOnDelete: boolean) {
  return defineStore(id, () => {
    const items = ref<Workspace[]>([]);
    const loaded = ref(false);
    const state = ref<StreamState>('connecting');
    const templates = ref<Template[]>([]);
    const volumes = ref<Volume[]>([]);

    let stream: EventStream | null = null;
    let retryTimer: ReturnType<typeof setTimeout> | undefined;
    let retries = 0;

    const templateByName = computed(() => new Map(templates.value.map((t) => [t.name, t])));

    function upsert(ws: Workspace): void {
      const i = items.value.findIndex((x) => x.owner === ws.owner && x.name === ws.name);
      if (i >= 0) items.value[i] = ws;
      else items.value = [...items.value, ws].sort(byOwnerAndName);
    }

    function remove(owner: string, name: string): void {
      items.value = items.value.filter((x) => x.owner !== owner || x.name !== name);
    }

    function connect(): void {
      if (stream) return;
      clearTimeout(retryTimer);
      state.value = retries === 0 ? 'connecting' : 'reconnecting';
      const s = createStream(path);
      stream = s;
      s.addEventListener('snapshot', (e) => {
        items.value = JSON.parse(e.data) as Workspace[];
        loaded.value = true;
        state.value = 'live';
        retries = 0;
      });
      s.addEventListener('upsert', (e) => upsert(JSON.parse(e.data) as Workspace));
      s.addEventListener('delete', (e) => {
        const gone = JSON.parse(e.data) as { owner: string; name: string };
        remove(gone.owner, gone.name);
        // A deleted workspace may have left its home volume behind.
        if (reloadVolumesOnDelete) void loadVolumes();
      });
      s.addEventListener('signout', () => {
        disconnect();
        reportUnauthorized();
      });
      s.onerror = () => {
        if (s.readyState !== CLOSED) {
          // The browser reconnects by itself and receives a new snapshot.
          state.value = 'reconnecting';
          return;
        }
        // The server refused the stream; check the session before trying again.
        stream = null;
        state.value = 'reconnecting';
        const delay = retryDelays[Math.min(retries, retryDelays.length - 1)];
        retries++;
        retryTimer = setTimeout(() => void retry(), delay);
      };
    }

    async function retry(): Promise<void> {
      try {
        await getJSON('/api/me'); // answers 401 to the unauthorized handler when signed out
      } catch {
        return;
      }
      connect();
    }

    function disconnect(): void {
      clearTimeout(retryTimer);
      stream?.close();
      stream = null;
      retries = 0;
    }

    async function loadTemplates(): Promise<void> {
      templates.value = await workspacesApi.templates();
    }

    async function loadVolumes(): Promise<void> {
      volumes.value = await workspacesApi.volumes();
    }

    return {
      items,
      loaded,
      state,
      templates,
      volumes,
      templateByName,
      upsert,
      remove,
      connect,
      disconnect,
      loadTemplates,
      loadVolumes,
    };
  });
}

// The signed-in user's workspaces (FP5-F-02).
export const useWorkspacesStore = defineWorkspacesStore('workspaces', eventsPath, true);

// The workspaces of all users, for admins (FP8-F-02).
export const useAdminWorkspacesStore = defineWorkspacesStore(
  'admin-workspaces',
  adminEventsPath,
  false,
);
