<script setup lang="ts">
import { mdiCheck, mdiContentCopy } from '@mdi/js';
import { computed, ref, watch } from 'vue';
import { settingsApi, type OidcChange, type OidcSetting, type OidcTest } from '../../api/settings';
import ErrorAlert from '../ErrorAlert.vue';
import { caRule } from '../backups/backups';
import SettingCard from './SettingCard.vue';
import {
  differences,
  domainsRule,
  fromForm,
  issuerRule,
  secretKept,
  signedOut,
  toForm,
  unrestricted,
} from './oidc';

// Sign-in through an identity provider (FP17-F-14, ADR-0028). The view creates this component anew
// after a change, so the form always starts with what is saved.
const props = defineProps<{
  setting: OidcSetting;
  busy: boolean;
  error: unknown;
  // OIDC was just saved and is on.
  saved: boolean;
}>();
const emit = defineEmits<{ change: [change: OidcChange | null]; dirty: [dirty: boolean] }>();

const form = ref(toForm(props.setting.value));
const now = computed(() => fromForm(toForm(props.setting.value)));
const next = computed(() => fromForm(form.value));
const kept = computed(() => secretKept(props.setting, form.value.issuer));

const issuerMissing = computed(() => form.value.enabled && !form.value.issuer.trim());
const requiredIssuer = (v: string) => (!issuerMissing.value ? issuerRule(v) : 'Enter the issuer');
const requiredClient = (v: string) =>
  !form.value.enabled || v.trim() !== '' || 'Enter the client ID';
const requiredSecret = (v: string) =>
  !form.value.enabled || kept.value || v !== '' || 'Enter the client secret for this issuer';
const dirty = computed(
  () => form.value.clientSecret !== '' || JSON.stringify(next.value) !== JSON.stringify(now.value),
);
watch(dirty, (v) => emit('dirty', v), { immediate: true });
const valid = computed(
  () =>
    requiredIssuer(form.value.issuer) === true &&
    requiredClient(form.value.clientId) === true &&
    requiredSecret(form.value.clientSecret) === true &&
    form.value.displayName.length <= 60 &&
    domainsRule(form.value.allowedDomains) === true &&
    caRule(form.value.caCertificate) === true,
);

const copied = ref(false);
async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(props.setting.redirectUri);
    copied.value = true;
  } catch {
    // Without clipboard access the user selects the text.
  }
}

// The test of the provider (FP17-F-11); its result is for the entered issuer and CA only.
const testing = ref(false);
const result = ref<OidcTest | null>(null);
const testError = ref<unknown>(null);
let round = 0;
watch([() => form.value.issuer, () => form.value.caCertificate], () => {
  round++;
  testing.value = false;
  result.value = testError.value = null;
});
async function test(): Promise<void> {
  const mine = ++round;
  testing.value = true;
  result.value = testError.value = null;
  try {
    const answer = await settingsApi.testOidc(next.value.issuer, next.value.caCertificate);
    if (mine === round) result.value = answer;
  } catch (e) {
    if (mine === round) testError.value = e;
  } finally {
    if (mine === round) testing.value = false;
  }
}

// Every change, also a reset, is shown before it is saved (FP17-F-15).
const preview = ref<{ reset: boolean } | null>(null);
const after = computed(() =>
  preview.value?.reset ? fromForm(toForm(props.setting.helm)) : next.value,
);
const rows = computed(() => {
  let secret = form.value.clientSecret ? 'replaced' : '';
  if (preview.value?.reset)
    secret = props.setting.helm.enabled ? 'from the Helm values' : 'removed';
  return differences(now.value, after.value, secret);
});
const losers = computed(() => signedOut(props.setting, after.value));
const otherClient = computed(
  () =>
    now.value.enabled &&
    after.value.enabled &&
    now.value.issuer === after.value.issuer &&
    now.value.clientId !== after.value.clientId,
);

function confirm(): void {
  const reset = preview.value?.reset;
  preview.value = null;
  emit('change', reset ? null : { ...next.value, clientSecret: form.value.clientSecret });
}
</script>

<template>
  <SettingCard
    title="Single sign-on (OIDC)"
    helm-key="webui.oidc"
    :helm-text="
      setting.helm.enabled ? `${setting.helm.issuer}, client ${setting.helm.clientId}` : 'off'
    "
    :changed="setting.changed"
    :dirty="dirty"
    :valid="valid"
    :busy="busy"
    :error="error"
    data-testid="setting-oidc"
    @save="preview = { reset: false }"
    @reset="preview = { reset: true }"
  >
    <p class="text-body-medium mb-4">
      Users sign in with their account at an identity provider, e.g. Keycloak, Entra ID or Google.
      Signing in with a password stays possible for local users.
    </p>
    <v-alert v-if="saved" type="info" variant="tonal" class="mb-4" data-testid="oidc-saved">
      Saved. Client ID, client secret and redirect URI are only proven by a sign-in: try one in a
      private window now, and stay signed in here until it works.
    </v-alert>
    <v-alert
      v-if="setting.value.enabled && !setting.localAdmin"
      type="warning"
      variant="tonal"
      class="mb-4"
      data-testid="oidc-no-local-admin"
    >
      No enabled admin can sign in with a password. If the provider fails, nobody can change this
      setting here. Create a local admin on the Users page.
    </v-alert>
    <v-alert
      v-if="unrestricted(next)"
      type="warning"
      variant="tonal"
      class="mb-4"
      data-testid="oidc-unrestricted"
    >
      Everyone with an account at this provider can sign up. Restrict it with email domains or
      groups below.
    </v-alert>

    <v-switch
      v-model="form.enabled"
      label="Sign in through an identity provider"
      hint="Turning it off keeps the settings below. Default: off."
      persistent-hint
      class="mb-4"
      data-testid="oidc-enabled"
    />
    <v-text-field
      :model-value="setting.redirectUri"
      label="Redirect URI"
      readonly
      hint="Register exactly this one at the provider."
      persistent-hint
      class="mb-4"
      data-testid="oidc-redirect-uri"
    >
      <template #append-inner>
        <v-btn
          :icon="copied ? mdiCheck : mdiContentCopy"
          variant="text"
          size="small"
          aria-label="Copy the redirect URI"
          @click="copy"
        />
      </template>
    </v-text-field>

    <div class="d-flex ga-3 mb-4">
      <v-text-field
        v-model="form.issuer"
        label="Issuer"
        :rules="[requiredIssuer]"
        maxlength="2048"
        spellcheck="false"
        hint="The provider's https:// address exactly as it names itself, including a final / if it has one. No default."
        persistent-hint
        data-testid="oidc-issuer"
      />
      <v-btn
        variant="tonal"
        class="mt-2"
        :loading="testing"
        :disabled="
          !form.issuer.trim() ||
          issuerRule(form.issuer) !== true ||
          caRule(form.caCertificate) !== true
        "
        data-testid="oidc-test"
        @click="test"
      >
        Test
      </v-btn>
    </div>
    <ErrorAlert :error="testError" class="mb-4" />
    <v-alert
      v-if="result"
      :type="result.ok ? 'success' : 'error'"
      variant="tonal"
      class="mb-4"
      data-testid="oidc-test-result"
    >
      <template v-if="result.ok">
        <p>The provider answers as {{ result.issuer }}.</p>
        <p>Scopes: {{ result.scopes?.join(', ') || 'not listed' }}</p>
        <p>Claims: {{ result.claims?.join(', ') || 'not listed' }}</p>
        <p>
          PKCE with S256:
          {{
            result.pkce?.includes('S256')
              ? 'supported'
              : 'not listed; many providers support it anyway'
          }}
        </p>
      </template>
      <template v-else>{{ result.message }}</template>
    </v-alert>

    <v-text-field
      v-model="form.clientId"
      label="Client ID"
      :rules="[requiredClient]"
      maxlength="256"
      spellcheck="false"
      hint="Of the client registered at the provider. No default."
      persistent-hint
      class="mb-4"
      data-testid="oidc-client-id"
    />
    <v-text-field
      :key="`secret-${kept}-${form.enabled}`"
      v-model="form.clientSecret"
      label="Client secret"
      type="password"
      autocomplete="new-password"
      :rules="[requiredSecret]"
      :placeholder="kept ? '••••••••' : undefined"
      :persistent-placeholder="kept"
      :hint="
        kept
          ? 'One is stored and never shown. Default: empty keeps it.'
          : 'It is stored in a Secret and never shown again. Another issuer needs its own. No default.'
      "
      persistent-hint
      class="mb-4"
      data-testid="oidc-client-secret"
    />
    <v-text-field
      v-model="form.displayName"
      label="Name"
      maxlength="60"
      hint="On the button of the sign-in page. Default: Single sign-on."
      persistent-hint
      class="mb-4"
      data-testid="oidc-name"
    />
    <v-combobox
      v-model="form.allowedDomains"
      label="Allowed email domains"
      multiple
      chips
      closable-chips
      :delimiters="[',', ' ']"
      :rules="[domainsRule]"
      hint="Who can sign up: users with a verified email in one of these domains, e.g. example.org, or in one of the groups below. Default: empty, no restriction."
      persistent-hint
      class="mb-4"
      data-testid="oidc-domains"
    />
    <v-combobox
      v-model="form.allowedGroups"
      label="Allowed groups"
      multiple
      chips
      closable-chips
      hint="Who can sign up: members of one of these groups; confirm each with Enter. Existing users are not checked again. Default: empty, no restriction."
      persistent-hint
      class="mb-4"
      data-testid="oidc-groups"
    />
    <v-text-field
      v-model="form.groupsClaim"
      label="Groups claim"
      maxlength="256"
      spellcheck="false"
      hint="Field of the ID token with the groups, also a path such as realm_access.roles. Default: groups."
      persistent-hint
      class="mb-4"
      data-testid="oidc-groups-claim"
    />
    <v-combobox
      v-model="form.scopes"
      label="Scopes"
      multiple
      chips
      closable-chips
      :delimiters="[',', ' ']"
      hint="What to ask the provider for. Default: empty, which means openid, email and profile, and the groups claim when groups are allowed above. If the provider knows no such scope, as Entra ID, enter email and profile. openid is always added."
      persistent-hint
      class="mb-4"
      data-testid="oidc-scopes"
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
      hint="Only for a provider whose certificate a private CA signed: that CA's certificate in PEM format. Default: empty, public CAs are trusted."
      persistent-hint
      data-testid="oidc-ca"
    />
  </SettingCard>

  <v-dialog
    :model-value="preview !== null"
    max-width="720"
    @update:model-value="(v: boolean) => !v && (preview = null)"
  >
    <v-card
      v-if="preview"
      :title="preview.reset ? 'Reset the sign-in to the Helm value?' : 'Change the sign-in?'"
      data-testid="oidc-preview"
    >
      <v-card-text>
        <v-table density="compact" class="mb-4">
          <thead>
            <tr>
              <th>Setting</th>
              <th>Now</th>
              <th>After</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="r in rows" :key="r.label">
              <td>{{ r.label }}</td>
              <td class="value">{{ r.before }}</td>
              <td class="value">{{ r.after }}</td>
            </tr>
            <tr v-if="rows.length === 0">
              <td colspan="3">The values are the same as now.</td>
            </tr>
          </tbody>
        </v-table>
        <v-alert
          v-if="losers.length > 0"
          type="warning"
          variant="tonal"
          class="mb-3"
          data-testid="oidc-signed-out"
        >
          <p>
            These users are signed out and cannot sign in afterwards:
            <strong>{{ losers.join(', ') }}</strong>. Their workspaces keep running.
          </p>
          <p v-if="after.enabled">
            At the other provider they are new users with a new, empty account.
          </p>
        </v-alert>
        <v-alert
          v-if="!setting.localAdmin"
          type="error"
          variant="tonal"
          class="mb-3"
          data-testid="oidc-lockout"
        >
          No enabled admin can sign in with a password. If the sign-in through the provider does not
          work after this change, nobody can undo it here.
        </v-alert>
        <v-alert v-if="otherClient" type="info" variant="tonal" class="mb-3">
          Some providers, such as Entra ID, give a user another identity per client. Existing users
          may then appear as new ones.
        </v-alert>
        <v-alert v-if="unrestricted(after)" type="warning" variant="tonal" class="mb-3">
          Everyone with an account at this provider can sign up.
        </v-alert>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="preview = null">Cancel</v-btn>
        <v-btn
          :color="losers.length > 0 || !setting.localAdmin ? 'error' : 'primary'"
          data-testid="oidc-confirm"
          @click="confirm"
        >
          {{ preview.reset ? 'Reset' : 'Save' }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<style scoped>
.value {
  overflow-wrap: anywhere;
}
</style>
