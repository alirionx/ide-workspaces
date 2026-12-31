<script setup lang="ts">
import { mdiDelete, mdiPlus } from '@mdi/js';
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue';
import { imagesApi, type ExtensionCheck, type ExtensionHit } from '../../api/images';
import { extensionErrors, maxExtensions, parseExtension } from './extensions';

// The VS Code extensions of an image (FP16-F-02), found with a search of Open VSX (FP16-F-12) or
// typed in. Every entry is looked up there while it is typed (FP16-F-04); the server checks again
// on saving.
const rows = defineModel<string[]>({ required: true });
const emit = defineEmits<{ valid: [valid: boolean] }>();

const typingPause = 500;
// The answers by entry; 'checking' while a request runs.
const checks = reactive<Record<string, ExtensionCheck | 'checking'>>({});
let timer: ReturnType<typeof setTimeout> | undefined;

const errors = computed(() => extensionErrors(rows.value));
const states = computed(() =>
  rows.value.map((row, i) => {
    const error = errors.value[i] ?? '';
    const check = checks[row.trim()];
    if (error || row.trim() === '' || !check) return { error, hint: '' };
    if (check === 'checking') return { error, hint: 'Checking Open VSX …' };
    switch (check.state) {
      case 'missing':
        return { error: 'Open VSX does not have it; replace or remove it.', hint: '' };
      case 'found':
        return {
          error,
          hint: `${check.name} by ${check.publisher}${check.verified ? '' : ' (publisher not verified by Open VSX)'}`,
        };
      default:
        return { error, hint: `Not checked: ${check.reason}. Saving stays possible.` };
    }
  }),
);
watch(
  () => states.value.every((s) => s.error === ''),
  (valid) => emit('valid', valid),
  { immediate: true },
);

async function check(entry: string): Promise<void> {
  const ref = parseExtension(entry);
  if (!ref || checks[entry]) return;
  checks[entry] = 'checking';
  try {
    checks[entry] = await imagesApi.checkExtension(ref.id, ref.version);
  } catch (e) {
    checks[entry] = { state: 'unchecked', reason: (e as Error).message.replace(/\.$/, '') };
  }
}

function checkAll(): void {
  rows.value.forEach((row, i) => {
    if (!errors.value[i]) void check(row.trim());
  });
}

watch(
  rows,
  () => {
    clearTimeout(timer);
    timer = setTimeout(checkAll, typingPause);
  },
  { deep: true, immediate: true },
);

// The search only helps: without it, or without an answer, extensions are typed in.
const enabled = ref(false);
const search = ref('');
const selected = ref<ExtensionHit | null>(null);
const found = ref<ExtensionHit[]>([]);
const answered = ref(false);
const busy = ref(false);
const searchError = ref('');
let seq = 0;
let searchTimer: ReturnType<typeof setTimeout> | undefined;
// Long descriptions would make the menu wider than the dialog (its width without the padding).
const fieldWidth = 852;

const listed = computed(
  () => new Set(rows.value.map((r) => (r.trim().split('@')[0] ?? '').toLowerCase())),
);
const hits = computed(() => found.value.filter((h) => !listed.value.has(h.id.toLowerCase())));
const noHits = computed(() => {
  if (search.value?.trim() && !answered.value) return 'Searching Open VSX …';
  if (!answered.value) return 'Type a name, e.g. yaml or python.';
  return found.value.length
    ? 'Everything found is in the list already.'
    : 'No extension found; if you know its ID, use "Add by ID".';
});

onMounted(async () => {
  try {
    enabled.value = (await imagesApi.searchExtensions('')).enabled;
  } catch {
    // Extensions are typed in as before.
  }
});

watch(search, () => {
  clearTimeout(searchTimer);
  seq++;
  busy.value = false;
  searchError.value = '';
  if (!search.value?.trim()) {
    found.value = [];
    answered.value = false;
    return;
  }
  searchTimer = setTimeout(() => void runSearch(), 300);
});

async function runSearch(): Promise<void> {
  const mine = ++seq;
  busy.value = true;
  try {
    const r = await imagesApi.searchExtensions(search.value.trim());
    if (mine !== seq) return;
    found.value = r.hits;
    answered.value = true;
  } catch (e) {
    if (mine !== seq) return;
    found.value = [];
    answered.value = true;
    searchError.value = `${(e as Error).message.replace(/\.$/, '')}. You can still add extensions by their ID.`;
  } finally {
    if (mine === seq) busy.value = false;
  }
}

function add(hit: ExtensionHit | null): void {
  if (hit) {
    // An empty row, e.g. from "Add by ID", is filled first.
    const empty = rows.value.findIndex((r) => r.trim() === '');
    if (empty >= 0) rows.value[empty] = hit.id;
    else rows.value.push(hit.id);
  }
  selected.value = null;
  // The field writes the name of the hit into the search after this.
  void nextTick(() => (search.value = ''));
}

const count = new Intl.NumberFormat('en', { notation: 'compact' });
const about = (hit: ExtensionHit) =>
  [
    hit.id,
    `${count.format(hit.downloads)} downloads`,
    ...(hit.verified ? [] : ['publisher not verified']),
  ].join(' · ');

onBeforeUnmount(() => {
  clearTimeout(timer);
  clearTimeout(searchTimer);
  seq++;
});
</script>

<template>
  <div data-testid="extensions">
    <div class="d-flex align-center mb-1">
      <div class="text-title-small">VS Code extensions</div>
      <v-spacer />
      <v-btn
        variant="text"
        size="small"
        :prepend-icon="mdiPlus"
        :disabled="rows.length >= maxExtensions"
        data-testid="add-extension"
        @click="rows.push('')"
      >
        Add by ID
      </v-btn>
    </div>
    <p class="text-body-small text-medium-emphasis mb-2">
      By their ID, e.g. redhat.vscode-yaml, or redhat.vscode-yaml@2.0.0 for a fixed version; without
      one, the build takes the newest stable version. They come from open-vsx.org, not from
      Microsoft's marketplace, so some are missing. Users can disable them, but not update or remove
      them. Default: none. Empty rows are dropped.
    </p>
    <v-autocomplete
      v-if="enabled"
      v-model="selected"
      v-model:search="search"
      :items="hits"
      item-title="name"
      item-value="id"
      return-object
      no-filter
      label="Add an extension"
      placeholder="Search Open VSX by name or description"
      density="compact"
      maxlength="200"
      :loading="busy"
      :disabled="rows.length >= maxExtensions"
      :error-messages="searchError"
      :hide-details="searchError === ''"
      :no-data-text="noHits"
      :menu-props="{ maxWidth: fieldWidth }"
      class="mb-3"
      data-testid="extension-search"
      @update:model-value="add"
    >
      <template #item="{ props: item, item: hit }">
        <v-list-item v-bind="item" :title="hit.name" :data-testid="`extension-hit-${hit.id}`">
          <div class="text-body-small">{{ about(hit) }}</div>
          <div class="text-body-small text-medium-emphasis text-truncate">
            {{ hit.description }}
          </div>
        </v-list-item>
      </template>
    </v-autocomplete>

    <div v-for="(_, i) in rows" :key="i" class="d-flex ga-2 align-start mb-3">
      <v-text-field
        v-model="rows[i]"
        label="Extension ID"
        density="compact"
        :error-messages="states[i]?.error"
        :hint="states[i]?.hint"
        persistent-hint
        :data-testid="`extension-${i}`"
      />
      <v-btn
        :icon="mdiDelete"
        variant="text"
        size="small"
        :aria-label="`Remove ${rows[i] || 'the extension'}`"
        :data-testid="`remove-extension-${i}`"
        @click="rows.splice(i, 1)"
      />
    </div>
  </div>
</template>
