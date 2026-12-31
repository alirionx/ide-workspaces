<script setup lang="ts">
import { mdiDelete, mdiPlus, mdiRefresh } from '@mdi/js';
import { computed, onMounted, reactive, ref } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import {
  settingsApi,
  type ContainerDefaults,
  type Settings,
  type SettingsChange,
} from '../api/settings';
import ErrorAlert from '../components/ErrorAlert.vue';
import PageHeader from '../components/PageHeader.vue';
import LimitFields from '../components/limits/LimitFields.vue';
import {
  fromForm,
  limitsText,
  quantityRule,
  sizeRule,
  toForm,
  validForm,
  type LimitsForm,
} from '../components/limits/limits';
import { cidrRule, opened, risks } from '../components/settings/networks';
import OidcSettings from '../components/settings/OidcSettings.vue';
import SettingCard from '../components/settings/SettingCard.vue';

// The platform settings for admins (FP9-F-22, ADR-0027): the default limits, the blocked networks,
// the container defaults and OIDC (FP-17) can be changed and reset to their Helm values.
type Key = keyof SettingsChange;

// The tab is part of the address, so that a reload or a link opens it. All tabs stay mounted: a
// change of the tab keeps unsaved input, and the tab is marked.
const tabs = [
  { value: 'limits', title: 'Limits' },
  { value: 'networks', title: 'Networks' },
  { value: 'sso', title: 'Single sign-on' },
] as const;
const route = useRoute();
const router = useRouter();
const tab = computed({
  get: () => tabs.find((t) => t.value === route.query.tab)?.value ?? 'limits',
  set: (value) => void router.replace({ query: { ...route.query, tab: value } }),
});

const settings = ref<Settings | null>(null);
const loading = ref(false);
const error = ref<unknown>(null);
const notice = ref('');
const busy = ref<Key | null>(null);
const errors = reactive<Record<Key, unknown>>({
  userLimits: null,
  egressBlockedCIDRs: null,
  containerDefaults: null,
  oidc: null,
});

const limits = ref<LimitsForm>(toForm({}));
const networks = ref<string[]>([]);
const network = ref('');
const defaults = ref<ContainerDefaults>({ cpu: '', memory: '' });
// Each round starts the OIDC form anew, which also forgets a typed client secret.
const oidcRound = ref(0);
const oidcSaved = ref(false);

// A change that opens networks waits for its own confirmation (FP9-F-21).
const opening = ref<{ ranges: string[]; value: string[] | null } | null>(null);
const understood = ref(false);

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

const limitsDirty = computed(
  () => !!settings.value && !same(fromForm(limits.value), settings.value.userLimits.value),
);
const networksDirty = computed(
  () => !!settings.value && !same(networks.value, settings.value.egressBlockedCIDRs.value),
);
const defaultsDirty = computed(
  () => !!settings.value && !same(defaults.value, settings.value.containerDefaults.value),
);
const oidcDirty = ref(false);
const unsaved = computed(() => ({
  limits: limitsDirty.value || defaultsDirty.value,
  networks: networksDirty.value,
  sso: oidcDirty.value,
}));
const cpuRule = quantityRule('500m', true);
const memoryRule = sizeRule('512Mi', true);
const defaultsValid = computed(
  () => cpuRule(defaults.value.cpu) === true && memoryRule(defaults.value.memory) === true,
);
const networkRule = (value: string) =>
  networks.value.includes(String(value ?? '').trim()) ? 'Already in the list' : cidrRule(value);

// take fills the form of one setting, or of all, and keeps the unsaved input of the others.
function take(s: Settings, key?: Key): void {
  settings.value = s;
  if (!key || key === 'userLimits') limits.value = toForm(s.userLimits.value);
  if (!key || key === 'egressBlockedCIDRs') networks.value = [...s.egressBlockedCIDRs.value];
  if (!key || key === 'containerDefaults') defaults.value = { ...s.containerDefaults.value };
  if (!key || key === 'oidc') {
    oidcRound.value++;
    oidcSaved.value = key === 'oidc' && s.oidc.value.enabled;
  }
}

async function load(): Promise<void> {
  loading.value = true;
  error.value = null;
  for (const key of Object.keys(errors) as Key[]) errors[key] = null;
  try {
    take(await settingsApi.get());
  } catch (e) {
    error.value = e;
  } finally {
    loading.value = false;
  }
}
onMounted(load);

async function save(key: Key, change: SettingsChange): Promise<void> {
  if (!settings.value) return;
  busy.value = key;
  errors[key] = null;
  try {
    take(await settingsApi.update(settings.value.version, change), key);
    notice.value =
      change[key] === null ? 'Reset to the Helm value.' : 'Saved; it applies within seconds.';
  } catch (e) {
    errors[key] = e;
  } finally {
    busy.value = null;
  }
}

function addNetwork(): void {
  const value = network.value.trim();
  if (!value || networkRule(value) !== true) return;
  networks.value = [...networks.value, value];
  network.value = '';
}

// saveNetworks asks first when a range is no longer blocked; null resets to the Helm value.
function saveNetworks(value: string[] | null): void {
  if (!settings.value) return;
  const { value: now, helm } = settings.value.egressBlockedCIDRs;
  const ranges = opened(now, value ?? helm);
  if (ranges.length === 0) {
    void save('egressBlockedCIDRs', { egressBlockedCIDRs: value });
    return;
  }
  understood.value = false;
  opening.value = { ranges, value };
}

function confirmOpening(): void {
  const change = opening.value;
  opening.value = null;
  if (change) void save('egressBlockedCIDRs', { egressBlockedCIDRs: change.value });
}
</script>

<template>
  <PageHeader title="Settings" subtitle="Defaults of the installation, for all users">
    <v-btn
      :icon="mdiRefresh"
      variant="text"
      aria-label="Reload the settings"
      :loading="loading"
      @click="load"
    />
  </PageHeader>

  <ErrorAlert :error="error" class="mb-4" />
  <v-progress-linear v-if="loading && !settings" indeterminate />

  <div v-if="settings" class="settings">
    <v-tabs v-model="tab" class="mb-4" data-testid="settings-tabs">
      <v-tab v-for="t in tabs" :key="t.value" :value="t.value" :data-testid="`tab-${t.value}`">
        {{ t.title }}
        <v-badge v-if="unsaved[t.value]" dot inline color="warning" label="Unsaved changes" />
      </v-tab>
    </v-tabs>
    <div v-show="tab === 'limits'" data-testid="panel-limits">
      <SettingCard
        title="Default limits per user"
        helm-key="userLimits"
        :helm-text="limitsText(settings.userLimits.helm)"
        :changed="settings.userLimits.changed"
        :dirty="limitsDirty"
        :valid="validForm(limits)"
        :busy="busy === 'userLimits'"
        :error="errors.userLimits"
        data-testid="setting-limits"
        @save="save('userLimits', { userLimits: fromForm(limits) })"
        @reset="save('userLimits', { userLimits: null })"
      >
        <p class="text-body-medium mb-4">
          They apply to every user without own limits; set exceptions on the
          <router-link :to="{ name: 'users' }">Users</router-link> page. Limits reserve nothing, and
          lowering one stops no running workspace.
        </p>
        <LimitFields v-model="limits" />
      </SettingCard>

      <SettingCard
        title="Defaults of containers"
        helm-key="operator.limitRange"
        :helm-text="`${settings.containerDefaults.helm.cpu} CPU · ${settings.containerDefaults.helm.memory} memory`"
        :changed="settings.containerDefaults.changed"
        :dirty="defaultsDirty"
        :valid="defaultsValid"
        :busy="busy === 'containerDefaults'"
        :error="errors.containerDefaults"
        data-testid="setting-defaults"
        @save="save('containerDefaults', { containerDefaults: { ...defaults } })"
        @reset="save('containerDefaults', { containerDefaults: null })"
      >
        <p class="text-body-medium mb-4">
          For containers without resources of their own in the namespaces of users. They hardly
          matter: workspaces and backups always set their own, those of a workspace come from its
          template. They apply to new containers only.
        </p>
        <div class="d-flex flex-wrap ga-3">
          <v-text-field
            v-model="defaults.cpu"
            label="CPU"
            :rules="[cpuRule]"
            :hint="`Cores, e.g. 500m. Default: ${settings.containerDefaults.helm.cpu}.`"
            persistent-hint
            data-testid="field-default-cpu"
          />
          <v-text-field
            v-model="defaults.memory"
            label="Memory"
            :rules="[memoryRule]"
            :hint="`E.g. 512Mi. Default: ${settings.containerDefaults.helm.memory}.`"
            persistent-hint
            data-testid="field-default-memory"
          />
        </div>
      </SettingCard>
    </div>
    <div v-show="tab === 'networks'" data-testid="panel-networks">
      <SettingCard
        title="Blocked networks"
        helm-key="operator.egressBlockedCIDRs"
        :helm-text="settings.egressBlockedCIDRs.helm.join(', ') || 'none'"
        :changed="settings.egressBlockedCIDRs.changed"
        :dirty="networksDirty"
        :valid="networks.length <= 100"
        :busy="busy === 'egressBlockedCIDRs'"
        :error="errors.egressBlockedCIDRs"
        data-testid="setting-networks"
        @save="saveNetworks([...networks])"
        @reset="saveNetworks(null)"
      >
        <p class="text-body-medium mb-4">
          Workspaces reach the internet, but not these IP ranges. The Kubernetes API server is
          always blocked and therefore not in the list. A change applies to running workspaces too;
          none restarts.
        </p>
        <v-list density="compact" border rounded class="mb-4" data-testid="networks">
          <v-list-item v-for="n in networks" :key="n" :data-testid="`network-${n}`">
            <code>{{ n }}</code>
            <template #append>
              <v-btn
                :icon="mdiDelete"
                variant="text"
                size="small"
                :aria-label="`Remove ${n}`"
                @click="networks = networks.filter((x) => x !== n)"
              />
            </template>
          </v-list-item>
          <v-list-item v-if="networks.length === 0" title="No network is blocked." />
        </v-list>
        <div class="d-flex ga-3">
          <v-text-field
            v-model="network"
            label="Add a network"
            :rules="[networkRule]"
            hint="An IPv4 or IPv6 range, e.g. 203.0.113.0/24. No default."
            persistent-hint
            data-testid="field-network"
            @keydown.enter.prevent="addNetwork"
          />
          <v-btn
            variant="tonal"
            class="mt-2"
            :prepend-icon="mdiPlus"
            :disabled="!network.trim() || networkRule(network) !== true"
            data-testid="add-network"
            @click="addNetwork"
          >
            Add
          </v-btn>
        </div>
      </SettingCard>
    </div>
    <div v-show="tab === 'sso'" data-testid="panel-sso">
      <OidcSettings
        :key="oidcRound"
        :setting="settings.oidc"
        :busy="busy === 'oidc'"
        :error="errors.oidc"
        :saved="oidcSaved"
        @dirty="(v: boolean) => (oidcDirty = v)"
        @change="(oidc) => save('oidc', { oidc })"
      />
    </div>
  </div>

  <v-dialog
    :model-value="opening !== null"
    max-width="560"
    @update:model-value="(v: boolean) => !v && (opening = null)"
  >
    <v-card v-if="opening" title="Open these networks?" data-testid="open-networks">
      <v-card-text>
        <p class="text-body-medium mb-2">
          All workspaces of all users can reach these ranges afterwards, unless another entry of the
          list covers them:
        </p>
        <ul class="ml-5 mb-3">
          <li v-for="r in opening.ranges" :key="r">
            <code>{{ r }}</code>
          </li>
        </ul>
        <v-alert
          v-for="r in risks(opening.ranges)"
          :key="r"
          type="warning"
          variant="tonal"
          density="compact"
          class="mb-3"
        >
          {{ r }}
        </v-alert>
        <v-checkbox
          v-model="understood"
          label="I want workspaces to reach these networks"
          hide-details
          data-testid="understood"
        />
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="opening = null">Cancel</v-btn>
        <v-btn
          color="error"
          :disabled="!understood"
          data-testid="confirm-open"
          @click="confirmOpening"
        >
          Open the networks
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>

  <v-snackbar
    :model-value="notice !== ''"
    :timeout="3000"
    color="success"
    @update:model-value="(v: boolean) => !v && (notice = '')"
  >
    {{ notice }}
  </v-snackbar>
</template>

<style scoped>
.settings {
  max-width: 960px;
}
</style>
