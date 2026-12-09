<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue';
import { useTheme } from 'vuetify';
import type { monaco as Monaco } from '../monaco/setup';

// A read-only YAML view (FP5-F-11), or with original a side-by-side diff (FP5-F-05, NF-09). JSON,
// a subset of YAML, is shown with the YAML highlighting too (FP11-F-04).
const props = withDefaults(defineProps<{ value: string; original?: string; height?: string }>(), {
  original: undefined,
  height: '420px',
});

const el = ref<HTMLElement | null>(null);
const theme = useTheme();
let api: typeof Monaco | undefined;
let editor: Monaco.editor.IStandaloneCodeEditor | Monaco.editor.IStandaloneDiffEditor | undefined;
let models: Monaco.editor.ITextModel[] = [];

const editorTheme = () => (theme.current.value.dark ? 'vs-dark' : 'vs');

function setValues(): void {
  if (!api || !editor) return;
  for (const m of models) m.dispose();
  const modified = api.editor.createModel(props.value, 'yaml');
  if (props.original === undefined) {
    models = [modified];
    (editor as Monaco.editor.IStandaloneCodeEditor).setModel(modified);
  } else {
    const original = api.editor.createModel(props.original, 'yaml');
    models = [original, modified];
    (editor as Monaco.editor.IStandaloneDiffEditor).setModel({ original, modified });
  }
}

onMounted(async () => {
  api = (await import('../monaco/setup')).monaco;
  if (!el.value) return;
  const options = {
    readOnly: true,
    automaticLayout: true,
    minimap: { enabled: false },
    scrollBeyondLastLine: false,
    fontSize: 13,
    theme: editorTheme(),
  };
  editor =
    props.original === undefined
      ? api.editor.create(el.value, options)
      : api.editor.createDiffEditor(el.value, { ...options, renderSideBySide: true });
  setValues();
});

watch(() => [props.value, props.original], setValues);
watch(
  () => theme.current.value.dark,
  () => api?.editor.setTheme(editorTheme()),
);

onBeforeUnmount(() => {
  editor?.dispose();
  for (const m of models) m.dispose();
});
</script>

<template>
  <div ref="el" class="code-view" :style="{ height }" data-testid="code-view" />
</template>

<style scoped>
.code-view {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 4px;
}
</style>
