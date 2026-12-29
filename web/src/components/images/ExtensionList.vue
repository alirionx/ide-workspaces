<script setup lang="ts">
import { mdiDelete, mdiPlus } from '@mdi/js';
import { computed, onBeforeUnmount, reactive, watch } from 'vue';
import { imagesApi, type ExtensionCheck } from '../../api/images';
import { extensionErrors, maxExtensions, parseExtension } from './extensions';

// The VS Code extensions of an image (FP16-F-02). Every entry is looked up in Open VSX while it is
// typed (FP16-F-04); the server checks again on saving.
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
onBeforeUnmount(() => clearTimeout(timer));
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
        Add
      </v-btn>
    </div>
    <p class="text-body-small text-medium-emphasis mb-2">
      E.g. redhat.vscode-yaml, or redhat.vscode-yaml@2.0.0 for a fixed version; without one, the
      build takes the newest stable version. They come from open-vsx.org, not from Microsoft's
      marketplace, so some are missing. Users can disable them, but not update or remove them.
      Default: none. Empty rows are dropped.
    </p>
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
