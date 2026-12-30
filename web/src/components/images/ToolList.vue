<script setup lang="ts">
import { mdiDelete, mdiPlus } from '@mdi/js';
import { computed, onMounted, ref, watch } from 'vue';
import { imagesApi, type ListedTool } from '../../api/images';
import { maxTools, newRow, searchTools, toolErrors, type ToolRow } from './tools';

// The command-line tools of an image (FP19-F-04 to FP19-F-06): chosen from the list the web UI
// ships, or from an own source. The build of the image installs them (ADR-0030).
const rows = defineModel<ToolRow[]>({ required: true });
const emit = defineEmits<{ valid: [valid: boolean] }>();

const list = ref<ListedTool[] | null>(null);
const listError = ref('');
const search = ref('');
const selected = ref<ListedTool | null>(null);
// Long descriptions would make the menu wider than the dialog (its width without the padding).
const fieldWidth = 852;

const hits = computed(() =>
  searchTools(list.value ?? [], search.value).filter(
    (t) => !rows.value.some((r) => r.name.trim() === t.name),
  ),
);
const errors = computed(() => toolErrors(rows.value, list.value));
const descriptions = computed(() => new Map(list.value?.map((t) => [t.name, t])));
watch(
  () => rows.value.length <= maxTools && errors.value.every((e) => Object.keys(e).length === 0),
  (valid) => emit('valid', valid),
  { immediate: true },
);

onMounted(async () => {
  try {
    list.value = await imagesApi.tools();
  } catch (e) {
    listError.value = `The list of tools could not be loaded: ${(e as Error).message}`;
  }
});

function add(tool: ListedTool | null): void {
  if (tool) rows.value.push(newRow('list', tool.name));
  selected.value = null;
  search.value = '';
}

// about tells what a tool of the list brings: its programs, if they are called differently.
function about(tool: ListedTool | undefined): string {
  if (!tool) return '';
  const programs = tool.programs.filter((p) => p !== tool.name);
  return [programs.length ? `Programs: ${tool.programs.join(', ')}.` : '', tool.description]
    .filter((s) => s !== '')
    .join(' ');
}
</script>

<template>
  <div data-testid="tools">
    <div class="d-flex align-center mb-1">
      <div class="text-title-small">Command-line tools</div>
      <v-spacer />
      <v-menu>
        <template #activator="{ props: menu }">
          <v-btn
            v-bind="menu"
            variant="text"
            size="small"
            :prepend-icon="mdiPlus"
            :disabled="rows.length >= maxTools"
            data-testid="add-own-tool"
          >
            Own source
          </v-btn>
        </template>
        <v-list density="compact">
          <v-list-item
            title="GitHub releases"
            subtitle="A public repository"
            data-testid="add-github-tool"
            @click="rows.push(newRow('github'))"
          />
          <v-list-item
            title="URL with checksum"
            subtitle="A program or an archive"
            data-testid="add-url-tool"
            @click="rows.push(newRow('url'))"
          />
        </v-list>
      </v-menu>
    </div>
    <p class="text-body-small text-medium-emphasis mb-2">
      E.g. kubectl, oc or clusterctl. They are in the terminal of every workspace of the image and
      take no space in the home. Without a version the build takes the newest one; to update a tool,
      save the image with a higher version. Each tool makes the image larger, some by more than 100
      MB. Add languages, and tools that need one such as Ansible or the Azure CLI, as Features.
      Default: none.
    </p>
    <v-autocomplete
      v-model="selected"
      v-model:search="search"
      :items="hits"
      item-title="name"
      item-value="name"
      return-object
      no-filter
      label="Add a tool"
      placeholder="Search by name or description"
      density="compact"
      :loading="list === null && listError === ''"
      :disabled="rows.length >= maxTools"
      :error-messages="listError"
      :hide-details="listError === ''"
      no-data-text="No tool found; use an own source."
      :menu-props="{ maxWidth: fieldWidth }"
      class="mb-3"
      data-testid="tool-search"
      @update:model-value="add"
    >
      <template #item="{ props: item, item: tool }">
        <v-list-item
          v-bind="item"
          :title="tool.name"
          :subtitle="about(tool)"
          :data-testid="`tool-hit-${tool.name}`"
        />
      </template>
    </v-autocomplete>

    <div v-for="(row, i) in rows" :key="i" class="mb-3" :data-testid="`tool-${i}`">
      <div class="d-flex flex-wrap ga-2 align-start">
        <v-text-field
          v-model="row.name"
          :label="row.kind === 'list' ? 'Tool' : 'Program name'"
          density="compact"
          :readonly="row.kind === 'list'"
          :error-messages="errors[i]?.name"
          :hint="
            row.kind === 'list'
              ? about(descriptions.get(row.name))
              : 'What users type in the terminal, e.g. tkn.'
          "
          persistent-hint
          class="tool-field"
          :data-testid="`tool-name-${i}`"
        />
        <v-text-field
          v-if="row.kind === 'github'"
          v-model="row.github"
          label="GitHub repository"
          density="compact"
          :error-messages="errors[i]?.github"
          hint="owner/repository with releases, e.g. tektoncd/cli."
          persistent-hint
          class="tool-field"
          :data-testid="`tool-github-${i}`"
        />
        <v-text-field
          v-if="row.kind === 'url'"
          v-model="row.url"
          label="URL"
          density="compact"
          :error-messages="errors[i]?.url"
          hint="A Linux program or an archive with it, e.g. https://example.org/acme-1.2.0.tar.gz."
          persistent-hint
          class="tool-field"
          :data-testid="`tool-url-${i}`"
        />
        <v-text-field
          v-if="row.kind === 'url'"
          v-model="row.sha256"
          label="SHA-256 checksum"
          density="compact"
          :error-messages="errors[i]?.sha256"
          hint="From the publisher, or of a file you trust: sha256sum <file>."
          persistent-hint
          class="tool-field"
          :data-testid="`tool-sha256-${i}`"
        />
        <v-text-field
          v-else
          v-model="row.version"
          label="Version"
          density="compact"
          :error-messages="errors[i]?.version"
          hint="E.g. 4.20 or 4.20.3. Default: newest."
          persistent-hint
          class="tool-version"
          :data-testid="`tool-version-${i}`"
        />
        <v-btn
          :icon="mdiDelete"
          variant="text"
          size="small"
          :aria-label="`Remove ${row.name || 'the tool'}`"
          :data-testid="`remove-tool-${i}`"
          @click="rows.splice(i, 1)"
        />
      </div>
    </div>
    <p
      v-if="rows.some((r) => r.kind !== 'list')"
      class="text-body-small text-medium-emphasis"
      data-testid="own-source-note"
    >
      The program of an own source runs in every workspace of the image: use only sources you trust.
    </p>
  </div>
</template>

<style scoped>
.tool-field {
  flex: 2 1 240px;
}
.tool-version {
  flex: 1 1 160px;
}
</style>
