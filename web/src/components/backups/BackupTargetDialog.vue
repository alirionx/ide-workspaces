<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import {
  backupsApi,
  type BackupTarget,
  type BackupTargetState,
  type PutBackupTargetRequest,
} from '../../api/backups';
import ErrorAlert from '../ErrorAlert.vue';
import { bucketRule, caRule, endpointRule, keyRule, prefixRule, regionRule } from './backups';

// Sets a new target, connects an existing repository with its password (FP14-F-04), or changes the
// keys of the stored target (FP14-F-01).
const props = defineProps<{ target: BackupTarget | null; username: string }>();
const open = defineModel<boolean>({ required: true });
const emit = defineEmits<{ saved: [state: BackupTargetState] }>();

const empty = (): PutBackupTargetRequest => ({
  endpoint: '',
  region: '',
  bucket: '',
  prefix: '',
  accessKey: '',
  secretKey: '',
  password: '',
  caCertificate: '',
});
const form = ref(empty());
const connect = ref(false);
const saving = ref(false);
const error = ref<unknown>(null);

watch(open, (value) => {
  if (!value) return;
  const t = props.target;
  form.value = {
    ...empty(),
    endpoint: t?.endpoint ?? '',
    region: t?.region ?? '',
    bucket: t?.bucket ?? '',
    prefix: t?.prefix ?? props.username,
    caCertificate: t?.caCertificate ?? '',
  };
  connect.value = false;
  error.value = null;
});

// A repository that works stays where it is; only a target that failed can be corrected.
const fixed = computed(() => props.target?.phase === 'Ready');
const keysOptional = computed(
  () => !!props.target && form.value.endpoint.trim() === props.target.endpoint,
);

function secretRule(other: string): (v: string) => true | string {
  return (v) => (keysOptional.value && v === '' && other === '' ? true : keyRule(v));
}
const accessKeyRule = computed(() => secretRule(form.value.secretKey));
const secretKeyRule = computed(() => secretRule(form.value.accessKey));

const valid = computed(
  () =>
    endpointRule(form.value.endpoint) === true &&
    regionRule(form.value.region) === true &&
    bucketRule(form.value.bucket) === true &&
    prefixRule(form.value.prefix) === true &&
    caRule(form.value.caCertificate) === true &&
    accessKeyRule.value(form.value.accessKey) === true &&
    secretKeyRule.value(form.value.secretKey) === true &&
    (!connect.value || form.value.password !== ''),
);

async function submit(): Promise<void> {
  saving.value = true;
  error.value = null;
  try {
    const f = form.value;
    const state = await backupsApi.putTarget({
      endpoint: f.endpoint.trim(),
      region: f.region.trim(),
      bucket: f.bucket.trim(),
      prefix: f.prefix.trim(),
      accessKey: f.accessKey,
      secretKey: f.secretKey,
      password: connect.value ? f.password : '',
      caCertificate: f.caCertificate.trim(),
    });
    form.value = empty();
    emit('saved', state);
    open.value = false;
  } catch (e) {
    error.value = e;
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <v-dialog v-model="open" max-width="600" scrollable>
    <v-card :title="target ? 'Change the backup target' : 'Set up the backup target'">
      <v-card-text>
        <v-form id="backup-target-form" @submit.prevent="submit">
          <v-text-field
            v-model="form.endpoint"
            label="Endpoint"
            :rules="[endpointRule]"
            :disabled="fixed"
            hint="The https:// address of the S3 server, without the bucket, e.g. https://s3.example.com. No default."
            persistent-hint
            autofocus
            class="mb-3"
            data-testid="field-backup-endpoint"
          />
          <v-text-field
            v-model="form.bucket"
            label="Bucket"
            :rules="[bucketRule]"
            :disabled="fixed"
            hint="An existing bucket; it is not created for you. No default."
            persistent-hint
            class="mb-3"
            data-testid="field-backup-bucket"
          />
          <v-text-field
            v-model="form.prefix"
            label="Prefix"
            :rules="[prefixRule]"
            :disabled="fixed"
            hint="The folder in the bucket that holds the backups. Default: your username."
            persistent-hint
            class="mb-3"
            data-testid="field-backup-prefix"
          />
          <p v-if="fixed" class="text-body-small text-medium-emphasis mb-3">
            To use another bucket, remove this target and set up a new one.
          </p>
          <v-text-field
            v-model="form.region"
            label="Region"
            :rules="[regionRule]"
            hint="Only if your provider asks for one, e.g. eu-central-1. Default: empty."
            persistent-hint
            class="mb-3"
            data-testid="field-backup-region"
          />
          <v-textarea
            v-model="form.caCertificate"
            label="CA certificate"
            :rules="[caRule]"
            rows="3"
            max-rows="8"
            auto-grow
            spellcheck="false"
            placeholder="-----BEGIN CERTIFICATE-----"
            hint="Only for a server whose certificate a private CA signed: that CA's certificate in PEM format. Default: empty, public CAs are trusted."
            persistent-hint
            class="mb-3"
            data-testid="field-backup-ca"
          />
          <v-text-field
            v-model="form.accessKey"
            label="Access key"
            :rules="[accessKeyRule]"
            autocomplete="off"
            :hint="`Needs to read, write and delete in the bucket. ${target ? 'Default: the stored key.' : 'No default.'}`"
            persistent-hint
            class="mb-3"
            data-testid="field-backup-access-key"
          />
          <v-text-field
            v-model="form.secretKey"
            label="Secret key"
            type="password"
            :rules="[secretKeyRule]"
            autocomplete="new-password"
            :hint="`Stored in a Kubernetes Secret and never shown again. ${target ? 'Default: the stored key.' : 'No default.'}`"
            persistent-hint
            class="mb-3"
            data-testid="field-backup-secret-key"
          />
          <template v-if="!fixed">
            <v-switch
              v-model="connect"
              label="The bucket already holds my backups"
              color="primary"
              hint="Connects them with their encryption password. Default: off, a new password is generated and shown once."
              persistent-hint
              inset
              class="mb-3"
              data-testid="field-backup-connect"
            />
            <v-text-field
              v-if="connect"
              v-model="form.password"
              label="Encryption password"
              type="password"
              autocomplete="new-password"
              hint="The password shown when the backups were first set up. No default."
              persistent-hint
              class="mb-3"
              data-testid="field-backup-password"
            />
          </template>
        </v-form>
        <ErrorAlert :error="error" />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">Cancel</v-btn>
        <v-btn
          type="submit"
          form="backup-target-form"
          color="primary"
          :loading="saving"
          :disabled="!valid"
          data-testid="save-backup-target"
          >Save</v-btn
        >
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>
