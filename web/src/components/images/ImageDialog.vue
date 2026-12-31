<script setup lang="ts">
import { mdiArrowLeft, mdiArrowRight, mdiFileImport } from '@mdi/js';
import { computed, defineAsyncComponent, ref, watch } from 'vue';
import { useDisplay } from 'vuetify';
import { imagesApi, type Image, type ImageRequest } from '../../api/images';
import ErrorAlert from '../ErrorAlert.vue';
import ExtensionList from './ExtensionList.vue';
import FeatureList from './FeatureList.vue';
import ToolList from './ToolList.vue';
import { importDevcontainer, type ImportResult } from './devcontainer';
import { parseSettings, settingsError, settingsText } from './extensions';
import {
  compareVersions,
  fromRows,
  imageNameRule,
  nextVersion,
  optionsError,
  toRows,
  versionRule,
  type FeatureRow,
} from './images';
import { fromToolRows, toToolRows, type ToolRow } from './tools';

// Monaco loads only when a preview is shown.
const CodeView = defineAsyncComponent(() => import('../CodeView.vue'));

// Creates an image or changes one (FP11-F-04) in steps: the form, a preview of devcontainer.json
// (for a change, a diff against the committed file, NF-09), then one commit. A change must raise
// the version and starts from the blob SHA read here; the server refuses anything else. All steps
// stay mounted, so that each keeps its input and tells whether it is valid.
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ repo: string; image: string | null; defaultBaseImage: string }>();
const emit = defineEmits<{ saved: [image: Image] }>();

const name = ref('');
const description = ref('');
const version = ref('');
const baseImage = ref('');
const rows = ref<FeatureRow[]>([]);
const extensions = ref<string[]>([]);
const extensionsValid = ref(true);
const settings = ref('');
const tools = ref<ToolRow[]>([]);
const toolsValid = ref(true);
const current = ref<Image | null>(null);
const preview = ref<Image | null>(null);
const loading = ref(false);
const step = ref(1);
// On a phone the steps are numbers only, and the name of the current one is below the title.
const { xs } = useDisplay();
let previews = 0;
const busy = ref(false);
const error = ref<unknown>(null);
// The import of a devcontainer.json, for new images only (FP12-F-09).
const importing = ref(false);
const importText = ref('');
const importError = ref('');
const imported = ref<ImportResult | null>(null);
const fileInput = ref<HTMLInputElement | null>(null);

const importSummary = computed(() => {
  const r = imported.value;
  if (!r) return '';
  const parts = [`${r.features.length} Feature(s)`];
  if (r.extensions.length) parts.push(`${r.extensions.length} extension(s)`);
  const settingsCount = Object.keys(r.settings).length;
  if (settingsCount) parts.push(`${settingsCount} setting(s)`);
  if (r.tools.length) parts.push(`${r.tools.length} tool(s)`);
  if (r.name) parts.push('the name');
  return parts.join(', ').replace(/, ([^,]*)$/, ' and $1');
});

const editing = computed(() => props.image !== null);
// An empty name shows no error when the field loses the focus: the shorter text would move the
// buttons below away under the mouse, and their first click would be lost. Preview stays off.
const nameRule = (v: string) => v === '' || imageNameRule(v);
const versionHint = computed(() =>
  current.value
    ? `Must be higher than ${current.value.version}: a version is built once, so its tag never changes. Default: the next patch version.`
    : 'X.Y.Z, the tag of the built image. Default: 1.0.0.',
);
const versionRules = [
  versionRule,
  (v: string) =>
    !current.value ||
    compareVersions(v, current.value.version) > 0 ||
    `Raise the version above ${current.value.version}.`,
];
// What is wrong in each step before the preview; '' if nothing.
const problems = computed(() => [
  !editing.value && name.value.trim() === ''
    ? 'Enter a name.'
    : !editing.value && imageNameRule(name.value) !== true
      ? 'Check the name.'
      : versionRules.some((r) => r(version.value) !== true)
        ? 'Check the version.'
        : '',
  rows.value.some((r) => optionsError(r.options) !== '') ? 'Check the options.' : '',
  toolsValid.value ? '' : 'Check the tools.',
  !extensionsValid.value
    ? 'Check the extensions.'
    : settingsError(settings.value) !== ''
      ? 'Check the settings.'
      : '',
]);
const valid = computed(() => problems.value.every((p) => p === ''));
const previewStep = 5;
const steps = computed(() => {
  const count = (n: number) => (n ? ` (${n})` : '');
  const editor = extensions.value.filter((e) => e.trim() !== '').length;
  return [
    'Basics',
    `Features${count(rows.value.filter((r) => r.id.trim() !== '').length)}`,
    `Tools${count(tools.value.filter((t) => t.name.trim() !== '').length)}`,
    `Editor${count(editor + (settings.value.trim() ? 1 : 0))}`,
  ];
});
// The step before the preview names what is missing in any of them.
const problem = computed(() => {
  const own = problems.value[step.value - 1];
  if (own || step.value !== previewStep - 1) return own ?? '';
  const i = problems.value.findIndex((p) => p !== '');
  return i < 0 ? '' : `${steps.value[i]}: ${problems.value[i]}`;
});

watch(open, async (value) => {
  if (!value) return;
  error.value = null;
  preview.value = null;
  step.value = 1;
  current.value = null;
  name.value = props.image ?? '';
  description.value = '';
  version.value = '1.0.0';
  baseImage.value = props.defaultBaseImage;
  rows.value = [];
  extensions.value = [];
  settings.value = '';
  tools.value = [];
  importing.value = false;
  importText.value = '';
  importError.value = '';
  imported.value = null;
  if (!props.image) return;
  loading.value = true;
  try {
    const img = await imagesApi.get(props.repo, props.image);
    current.value = img;
    description.value = img.description;
    version.value = nextVersion(img.version);
    baseImage.value = img.image;
    rows.value = toRows(img.features);
    extensions.value = [...img.extensions];
    settings.value = settingsText(img.settings);
    tools.value = toToolRows(img.tools);
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
});

// runImport prefills the form from the pasted or chosen devcontainer.json; it saves nothing.
function runImport(): void {
  try {
    const result = importDevcontainer(importText.value);
    if (result.name) name.value = result.name;
    rows.value = result.features;
    extensions.value = [...result.extensions];
    settings.value = settingsText(result.settings);
    tools.value = toToolRows(result.tools);
    imported.value = result;
    importing.value = false;
    importError.value = '';
  } catch (e) {
    importError.value = (e as Error).message;
  }
}

// chooseFile reads the chosen file in the browser and imports it.
async function chooseFile(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = '';
  if (!file) return;
  importText.value = await file.text();
  runImport();
}

function request(dryRun: boolean): ImageRequest {
  return {
    name: editing.value ? undefined : name.value.trim(),
    image: baseImage.value.trim(),
    features: fromRows(rows.value),
    version: version.value.trim(),
    description: description.value.trim(),
    extensions: extensions.value.map((e) => e.trim()).filter((e) => e !== ''),
    settings: parseSettings(settings.value),
    tools: fromToolRows(tools.value),
    sha: current.value?.sha,
    dryRun,
  };
}

async function send(dryRun: boolean): Promise<Image> {
  return props.image
    ? imagesApi.save(props.repo, props.image, request(dryRun))
    : imagesApi.create(props.repo, request(dryRun));
}

// The last step asks the server for the file; leaving the step drops it and a late answer.
watch(step, async (value) => {
  const mine = ++previews;
  error.value = null;
  preview.value = null;
  busy.value = false;
  if (value !== previewStep) return;
  busy.value = true;
  try {
    const image = await send(true);
    if (mine === previews) preview.value = image;
  } catch (e) {
    if (mine === previews) error.value = e;
  } finally {
    if (mine === previews) busy.value = false;
  }
});

async function commit(): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    emit('saved', await send(false));
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="900" scrollable>
    <v-card
      :title="editing ? `Edit ${image}` : 'New image'"
      :subtitle="xs ? (steps[step - 1] ?? 'Preview') : undefined"
      height="min(800px, calc(100vh - 48px))"
      data-testid="image-dialog"
    >
      <v-stepper
        v-model="step"
        :alt-labels="!xs"
        :mobile="xs"
        flat
        class="steps"
        data-testid="image-steps"
      >
        <v-stepper-header>
          <template v-for="(title, i) in steps" :key="i">
            <v-stepper-item
              :value="i + 1"
              :title="title"
              :aria-label="title"
              :color="step === i + 1 ? 'primary' : undefined"
              :error="problems[i] !== '' && step !== i + 1"
              editable
              :aria-current="step === i + 1 ? 'step' : undefined"
              :data-testid="`step-${i + 1}`"
            />
            <v-divider />
          </template>
          <v-stepper-item
            :value="previewStep"
            title="Preview"
            aria-label="Preview"
            :color="step === previewStep ? 'primary' : undefined"
            editable
            :disabled="!valid || loading"
            :aria-current="step === previewStep ? 'step' : undefined"
            data-testid="preview-image"
          />
        </v-stepper-header>
      </v-stepper>
      <v-divider />
      <v-card-text class="pt-5">
        <v-progress-linear v-if="loading" indeterminate class="mb-3" />
        <div v-show="step === 1">
          <template v-if="!editing">
            <div class="d-flex justify-end mb-2">
              <v-btn
                variant="text"
                size="small"
                :prepend-icon="mdiFileImport"
                data-testid="import-devcontainer"
                @click="importing = !importing"
              >
                Import devcontainer.json
              </v-btn>
            </div>
            <div v-if="importing" class="mb-4" data-testid="import-panel">
              <v-textarea
                v-model="importText"
                label="devcontainer.json"
                rows="6"
                class="mono"
                :error-messages="importError"
                hint="Paste the file or choose it; it is read in your browser only. Comments and trailing commas are fine. The import takes the name, the Features, the command-line tools and the VS Code extensions and settings, and saves nothing. Default: empty."
                persistent-hint
                data-testid="import-text"
              />
              <div class="d-flex ga-2 mt-2">
                <input
                  ref="fileInput"
                  type="file"
                  accept=".json,.jsonc,application/json"
                  hidden
                  data-testid="import-file"
                  @change="chooseFile"
                />
                <v-btn variant="text" @click="fileInput?.click()">Choose file</v-btn>
                <v-spacer />
                <v-btn
                  color="primary"
                  variant="tonal"
                  :disabled="importText.trim() === ''"
                  data-testid="run-import"
                  @click="runImport"
                >
                  Import
                </v-btn>
              </div>
            </div>
            <template v-if="imported">
              <v-alert
                type="success"
                variant="tonal"
                density="compact"
                class="mb-2"
                data-testid="import-result"
              >
                Imported {{ importSummary }}. Check the form; nothing is saved before the commit.
              </v-alert>
              <v-alert
                v-if="imported.image"
                type="info"
                variant="tonal"
                density="compact"
                class="mb-2"
                data-testid="import-image"
              >
                The file uses the image <code>{{ imported.image }}</code>. The base image stays the
                default, because an image must build on ide-workspaces-devbox-base; enter it by hand
                only if it does.
              </v-alert>
              <v-alert
                v-if="imported.skipped.length"
                type="warning"
                variant="tonal"
                density="compact"
                class="mb-3"
                data-testid="import-skipped"
              >
                Not imported:
                <ul class="ml-4">
                  <li v-for="s in imported.skipped" :key="s.key">
                    <code>{{ s.key }}</code>: {{ s.reason }}
                  </li>
                </ul>
              </v-alert>
            </template>
          </template>
          <v-text-field
            v-if="!editing"
            v-model="name"
            label="Name"
            :rules="[nameRule]"
            hint="The image's name in the registry, e.g. python; lowercase letters or digits, separated by dots, dashes or underscores. It cannot be changed later. No default."
            persistent-hint
            autofocus
            class="mb-3"
            data-testid="field-image-name"
          />
          <v-text-field
            v-model="description"
            label="Description"
            hint="What the image contains, e.g. Python 3.13 with uv. Default: none."
            persistent-hint
            class="mb-3"
            data-testid="field-description"
          />
          <v-text-field
            v-model="version"
            label="Version"
            :rules="versionRules"
            :hint="versionHint"
            persistent-hint
            class="mb-3"
            data-testid="field-version"
          />
          <v-text-field
            v-model="baseImage"
            label="Base image"
            :hint="`The image the Features are installed on; it must build on ide-workspaces-devbox-base, which runs code-server. Default: ${defaultBaseImage}.`"
            persistent-hint
            class="mb-4"
            data-testid="field-base-image"
          />
        </div>
        <FeatureList v-show="step === 2" v-model="rows" />
        <ToolList v-show="step === 3" v-model="tools" @valid="(v: boolean) => (toolsValid = v)" />
        <div v-show="step === 4">
          <ExtensionList v-model="extensions" @valid="(v: boolean) => (extensionsValid = v)" />
          <v-textarea
            v-model="settings"
            label="Editor settings (JSON)"
            rows="4"
            auto-grow
            max-rows="14"
            class="mono mt-4"
            :error-messages="settingsError(settings)"
            hint='Defaults for the editor, e.g. {"editor.formatOnSave": true}; the user&#39;s own settings win. Application-wide settings such as proxy, telemetry and Workspace Trust have no effect. They go into Git and the image, so never enter secrets. Default: none.'
            persistent-hint
            data-testid="field-settings"
          />
        </div>

        <v-progress-linear v-if="step === previewStep && busy && !preview" indeterminate />
        <template v-if="step === previewStep && preview">
          <p class="text-body-medium mb-2">
            <code>{{ preview.path }}</code> is committed to the repository; its CI then builds
            <code>{{ preview.reference }}:{{ preview.version }}</code
            >.
          </p>
          <v-alert
            v-if="preview.uncheckedExtensions?.length"
            type="warning"
            variant="tonal"
            density="compact"
            class="mb-2"
            data-testid="unchecked-extensions"
          >
            Open VSX could not be asked for {{ preview.uncheckedExtensions.join(', ') }}. If it does
            not have an extension, the build fails.
          </v-alert>
          <CodeView
            :value="preview.content"
            :original="preview.previous"
            height="380px"
            data-testid="image-preview"
          />
        </template>
        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>

      <v-card-actions>
        <v-btn
          v-if="step > 1"
          variant="text"
          :prepend-icon="mdiArrowLeft"
          data-testid="back"
          @click="step--"
        >
          Back
        </v-btn>
        <v-spacer />
        <span
          v-if="problem"
          class="text-body-small text-medium-emphasis mr-2"
          aria-live="polite"
          data-testid="step-problem"
        >
          {{ problem }}
        </span>
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          v-if="step < previewStep"
          color="primary"
          :append-icon="mdiArrowRight"
          :disabled="problem !== '' || loading"
          data-testid="next"
          @click="step++"
        >
          Next
        </v-btn>
        <v-btn
          v-else
          color="primary"
          :loading="busy"
          :disabled="!preview"
          data-testid="commit-image"
          @click="commit"
        >
          Commit and build
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.steps {
  flex: none;
}
.mono :deep(textarea) {
  font-family: monospace;
  font-size: 0.85rem;
}
</style>
