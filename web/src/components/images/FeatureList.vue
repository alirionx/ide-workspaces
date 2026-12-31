<script setup lang="ts">
import {
  mdiAlertOutline,
  mdiCheck,
  mdiChevronDown,
  mdiChevronUp,
  mdiDelete,
  mdiMagnify,
  mdiOpenInNew,
  mdiPlus,
} from '@mdi/js';
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue';
import { imagesApi, type FeatureHit, type FeatureInfo, type FeatureSearch } from '../../api/images';
import ErrorAlert from '../ErrorAlert.vue';
import { aboutOption, baseID, lookupID, majorOf, optionNames, withOption } from './features';
import { optionsError, type FeatureRow } from './images';

// The Dev Container Features of an image, with a search of the public catalog and the options of
// each Feature it knows (FP-18). The catalog only helps: any ID can be typed in, and saving does
// not ask it (FP18-F-08). Its texts come from the publishers and are shown as plain text.
const rows = defineModel<FeatureRow[]>({ required: true });

const enabled = ref(false);
const searching = ref(false);
const query = ref('');
const result = ref<FeatureSearch | null>(null);
const busy = ref(false);
const error = ref<unknown>(null);
let seq = 0;
let searchTimer: ReturnType<typeof setTimeout> | undefined;
let lookupTimer: ReturnType<typeof setTimeout> | undefined;

// What the catalog knows about the rows, by ID without version; null: not in the catalog.
const infos = reactive(new Map<string, FeatureInfo | null>());
const opened = reactive(new Set<string>());

onMounted(async () => {
  try {
    enabled.value = (await imagesApi.searchFeatures('')).enabled;
  } catch {
    return; // Without the catalog, Features are typed in as before.
  }
  void lookUp();
});
onBeforeUnmount(() => {
  clearTimeout(searchTimer);
  clearTimeout(lookupTimer);
  seq++;
});

watch(query, () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => void search(), 300);
});

async function search(): Promise<void> {
  const mine = ++seq;
  error.value = null;
  if (query.value.trim() === '') {
    result.value = null;
    busy.value = false;
    return;
  }
  busy.value = true;
  try {
    const r = await imagesApi.searchFeatures(query.value.trim());
    if (mine === seq) result.value = r;
  } catch (e) {
    if (mine !== seq) return;
    result.value = null;
    error.value = e;
  } finally {
    if (mine === seq) busy.value = false;
  }
}

const lookupIDs = computed(() => [
  ...new Set(rows.value.map((r) => lookupID(r.id)).filter((id) => id)),
]);
watch(
  () => lookupIDs.value.join(' '),
  () => {
    clearTimeout(lookupTimer);
    lookupTimer = setTimeout(() => void lookUp(), 400);
  },
);

// lookUp asks the catalog for the Features of the rows. Errors show up in the search only.
async function lookUp(): Promise<void> {
  if (!enabled.value) return;
  await Promise.all(
    lookupIDs.value
      .filter((id) => !infos.has(id))
      .map(async (id) => {
        try {
          infos.set(id, await imagesApi.featureInfo(id));
        } catch (e) {
          if ((e as { status?: number }).status === 404) infos.set(id, null);
        }
      }),
  );
}

const infoOf = (row: FeatureRow) => infos.get(baseID(row.id)) ?? null;
const listed = computed(() => new Set(rows.value.map((r) => baseID(r.id))));
const otherMajor = (row: FeatureRow, info: FeatureInfo) => {
  const major = majorOf(row.id);
  return major !== '' && major !== info.major ? major : '';
};
const isSet = (row: FeatureRow, name: string) => optionNames(row.options)?.includes(name) ?? false;

function add(hit: FeatureHit): void {
  if (listed.value.has(hit.id)) return;
  // An empty row, e.g. from "Add", is filled first.
  const row = { id: hit.reference, options: '' };
  const empty = rows.value.findIndex((r) => r.id.trim() === '' && r.options.trim() === '');
  if (empty >= 0) rows.value[empty] = row;
  else rows.value.push(row);
  opened.add(hit.id);
}

function toggle(row: FeatureRow): void {
  const id = baseID(row.id);
  if (!opened.delete(id)) opened.add(id);
}
</script>

<template>
  <div data-testid="features">
    <div class="d-flex align-center mb-1">
      <div class="text-title-small">Dev Container Features</div>
      <v-spacer />
      <v-btn
        v-if="enabled"
        variant="text"
        size="small"
        :prepend-icon="mdiMagnify"
        :aria-expanded="searching"
        data-testid="search-features"
        @click="searching = !searching"
      >
        Search
      </v-btn>
      <v-btn
        variant="text"
        size="small"
        :prepend-icon="mdiPlus"
        data-testid="add-feature"
        @click="rows.push({ id: '', options: '' })"
      >
        Add
      </v-btn>
    </div>
    <p class="text-body-small text-medium-emphasis mb-2">
      E.g. ghcr.io/devcontainers/features/node:2 with options {"version": "22"}. Features run as
      root during the image build. All but the official ones (ghcr.io/devcontainers/features) are
      third-party code: use only those you trust. The Dev Containers CLI orders them by their
      dependencies. Default: none. Rows without an ID are dropped.
    </p>

    <v-sheet v-if="searching" border rounded class="pa-3 mb-3" data-testid="feature-search">
      <v-text-field
        v-model="query"
        label="Search Features"
        placeholder="E.g. node, terraform or aws cli"
        density="compact"
        autofocus
        clearable
        maxlength="200"
        :loading="busy"
        hint="Searches ID, name, description and keywords of the public catalog; all words must occur. Default: empty."
        persistent-hint
        data-testid="feature-query"
      />
      <ErrorAlert :error="error" class="mt-2" />
      <template v-if="result">
        <p class="text-body-small mt-2 mb-1" aria-live="polite" data-testid="feature-total">
          <template v-if="result.total === 0">
            No Feature found; you can still add one by its ID.
          </template>
          <template v-else-if="result.total > result.hits.length">
            The first {{ result.hits.length }} of {{ result.total }} Features; add a word to narrow
            the search.
          </template>
          <template v-else>{{ result.total }} Feature(s)</template>
        </p>
        <div class="hits">
          <div
            v-for="hit in result.hits"
            :key="hit.id"
            class="hit d-flex ga-3 align-start py-2"
            :data-testid="`feature-hit-${hit.id}`"
          >
            <div class="flex-grow-1 hit-text">
              <div class="d-flex flex-wrap ga-2 align-center">
                <span class="text-body-medium font-weight-medium">{{ hit.name }}</span>
                <v-chip v-if="hit.official" size="x-small" color="primary">Official</v-chip>
                <v-chip v-if="hit.deprecated" size="x-small" color="warning">Deprecated</v-chip>
              </div>
              <code class="text-body-small">{{ hit.reference }}</code>
              <div v-if="hit.description" class="text-body-small">{{ hit.description }}</div>
              <div class="text-body-small text-medium-emphasis">
                <template v-if="hit.publisher">By {{ hit.publisher }}</template>
                <a
                  v-if="hit.documentationURL"
                  :href="hit.documentationURL"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="ml-2 text-primary"
                  >Documentation<v-icon :icon="mdiOpenInNew" size="x-small" class="ml-1"
                /></a>
              </div>
              <div v-if="hit.noEffect?.length" class="text-body-small text-warning">
                <v-icon :icon="mdiAlertOutline" size="x-small" /> No effect in workspaces:
                {{ hit.noEffect.join(', ') }}.
              </div>
            </div>
            <v-btn
              variant="tonal"
              size="small"
              :prepend-icon="listed.has(hit.id) ? mdiCheck : mdiPlus"
              :disabled="listed.has(hit.id)"
              :aria-label="`${listed.has(hit.id) ? 'Added' : 'Add'} ${hit.reference}`"
              :data-testid="`add-hit-${hit.id}`"
              @click="add(hit)"
            >
              {{ listed.has(hit.id) ? 'Added' : 'Add' }}
            </v-btn>
          </div>
        </div>
      </template>
    </v-sheet>

    <div v-for="(f, i) in rows" :key="i" class="mb-2" :data-testid="`feature-${i}`">
      <div class="d-flex flex-wrap ga-2 align-start">
        <v-text-field
          v-model="f.id"
          label="Feature ID"
          density="compact"
          hide-details
          class="feature-id"
          :data-testid="`feature-id-${i}`"
        />
        <v-text-field
          v-model="f.options"
          label="Options (JSON)"
          density="compact"
          :error-messages="optionsError(f.options)"
          :hide-details="optionsError(f.options) === ''"
          class="feature-options"
          :data-testid="`feature-options-${i}`"
        />
        <v-btn
          :icon="mdiDelete"
          variant="text"
          size="small"
          :aria-label="`Remove ${f.id || 'the Feature'}`"
          @click="rows.splice(i, 1)"
        />
      </div>
      <template v-for="info in [infoOf(f)]" :key="info?.id">
        <div v-if="info" :data-testid="`feature-info-${i}`">
          <div class="d-flex flex-wrap ga-2 align-center text-body-small text-medium-emphasis">
            <v-btn
              v-if="info.options.length"
              variant="text"
              size="small"
              :append-icon="opened.has(info.id) ? mdiChevronUp : mdiChevronDown"
              :aria-expanded="opened.has(info.id)"
              :data-testid="`toggle-options-${i}`"
              @click="toggle(f)"
            >
              Options ({{ info.options.length }})
            </v-btn>
            <span v-else class="px-3">{{ info.name }}, without options</span>
            <v-chip v-if="info.deprecated" size="x-small" color="warning">Deprecated</v-chip>
            <span v-if="info.noEffect?.length" class="text-warning">
              No effect in workspaces: {{ info.noEffect.join(', ') }}.
            </span>
            <span v-if="otherMajor(f, info)" class="text-warning" :data-testid="`other-major-${i}`">
              The catalog has version {{ info.major }}; the options of version
              {{ otherMajor(f, info) }} may differ.
            </span>
          </div>
          <v-list
            v-if="opened.has(info.id) && info.options.length"
            density="compact"
            class="options py-0"
          >
            <v-list-item
              v-for="o in info.options"
              :key="o.name"
              :disabled="optionsError(f.options) !== '' || isSet(f, o.name)"
              :append-icon="isSet(f, o.name) ? mdiCheck : mdiPlus"
              :data-testid="`option-${i}-${o.name}`"
              @click="f.options = withOption(f.options, o)"
            >
              <div class="text-body-medium">
                <code>{{ o.name }}</code>
              </div>
              <div class="text-body-small text-medium-emphasis">{{ aboutOption(o) }}</div>
            </v-list-item>
          </v-list>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.feature-id {
  flex: 2 1 320px;
}
.feature-options {
  flex: 1 1 220px;
}
.hits {
  max-height: 340px;
  overflow-y: auto;
}
.hit + .hit {
  border-top: thin solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.hit-text {
  min-width: 0;
  overflow-wrap: anywhere;
}
.options {
  max-height: 280px;
  overflow-y: auto;
}
</style>
