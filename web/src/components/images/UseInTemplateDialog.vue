<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from 'vue';
import { imagesApi, type Digest } from '../../api/images';
import { templatesApi, type AdminTemplate } from '../../api/templates';
import ErrorAlert from '../ErrorAlert.vue';
import { versionRule } from './images';

const CodeView = defineAsyncComponent(() => import('../CodeView.vue'));

// "Use in template" for admins (FP11-F-06): resolves the digest of a built version and pins it in
// a template that Helm does not manage, after a diff preview (NF-09). Workspaces of the template
// are then offered the update (FP2-F-07).
const open = defineModel<boolean>({ required: true });
const props = defineProps<{ repo: string; image: string; currentVersion: string }>();
const emit = defineEmits<{ used: [template: AdminTemplate] }>();

const templates = ref<AdminTemplate[]>([]);
const templateName = ref<string | null>(null);
const version = ref('');
const digest = ref<Digest | null>(null);
const resolving = ref(false);
const busy = ref(false);
const error = ref<unknown>(null);
let seq = 0;

const template = computed(() => templates.value.find((t) => t.name === templateName.value));
const repoChanges = computed(
  () => template.value !== undefined && (template.value.imageRepository ?? '') !== props.repo,
);
const before = computed(() =>
  template.value
    ? `image: ${template.value.image}\nimageRepository: ${template.value.imageRepository ?? ''}\n`
    : '',
);
const after = computed(() =>
  digest.value
    ? `image: ${digest.value.image}\nimageRepository: ${digest.value.imageRepository}\n`
    : '',
);

// immediate: the page creates the dialog already open.
watch(
  open,
  async (value) => {
    if (!value) return;
    error.value = null;
    digest.value = null;
    templateName.value = null;
    version.value = props.currentVersion;
    try {
      templates.value = (await templatesApi.list()).filter((t) => !t.managedByHelm);
    } catch (e) {
      error.value = e;
    }
    await resolve();
  },
  { immediate: true },
);

async function resolve(): Promise<void> {
  const mine = ++seq;
  digest.value = null;
  if (versionRule(version.value) !== true) return;
  resolving.value = true;
  error.value = null;
  try {
    const d = await imagesApi.digest(props.repo, props.image, version.value);
    if (mine === seq) digest.value = d;
  } catch (e) {
    if (mine === seq) error.value = e;
  } finally {
    if (mine === seq) resolving.value = false;
  }
}

async function use(): Promise<void> {
  if (!template.value || !digest.value) return;
  busy.value = true;
  error.value = null;
  try {
    emit(
      'used',
      await templatesApi.update(template.value.name, {
        image: digest.value.image,
        imageRepository: digest.value.imageRepository,
      }),
    );
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="820" scrollable>
    <v-card :title="`Use ${image} in a template`" data-testid="use-dialog">
      <v-card-text>
        <v-text-field
          v-model="version"
          label="Version"
          :rules="[versionRule]"
          hint="A built version; the template pins its digest, so the tag can never change under it. Default: the current version."
          persistent-hint
          class="mb-3"
          data-testid="field-use-version"
          @change="resolve"
          @keyup.enter="resolve"
        />
        <v-progress-linear v-if="resolving" indeterminate class="mb-3" />
        <p v-if="digest" class="text-body-medium mb-3" data-testid="digest">
          <code>{{ digest.image }}</code>
        </p>
        <v-select
          v-model="templateName"
          :items="templates"
          item-title="displayName"
          item-value="name"
          label="Template"
          hint="Templates of the Helm chart are changed in its values and are not listed. No default."
          persistent-hint
          no-data-text="No template created in the UI."
          class="mb-3"
          data-testid="field-template"
        />
        <template v-if="template && digest">
          <div class="text-title-small mb-2">Change of {{ template.name }}</div>
          <CodeView :value="after" :original="before" height="120px" />
          <p class="text-body-small text-medium-emphasis mt-2">
            Workspaces of the template are offered the update and keep their image until their
            owners update.
            <template v-if="repoChanges">
              The template's image repository changes; if the old or the new one has pull
              credentials, running workspaces of the template restart to use them.
            </template>
          </p>
        </template>
        <ErrorAlert :error="error" class="mt-3" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          color="primary"
          :loading="busy"
          :disabled="!template || !digest"
          data-testid="use-in-template"
          @click="use"
        >
          Use in template
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
