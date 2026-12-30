#!/usr/bin/env bash
# Installs Dex with test users in the kind cluster (`make dex-up`, FP4-F-15). Dex is served at
# https://app.<base domain>/dex on the Gateway's app listener (decision of 2026-12-05), so the
# browser and the web UI reach the same issuer: CoreDNS resolves the base domain to the Gateway
# inside the cluster. If the chart is installed, the web UI is switched to OIDC sign-in.
#
# With --provider-only (`make dex-provider`, FP-17) the Helm values stay as they are and nothing
# secret is printed: an admin, or the end-to-end test, sets Dex up on the Settings page.
#
# Test users (passwords are generated once and kept in the Secret dex-test-users):
#   alice  alice@example.org, verified, group developers (sample WorkspaceUser alice links to her)
#   bob    bob@example.org, verified
#   carol  carol@example.org, not verified: self sign-up is refused (FP4-F-05)
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require kubectl helm go openssl

DEX_VERSION="$(version cluster.dex)"
provider_only=""
[[ "${1:-}" != "--provider-only" ]] || provider_only=1
ISSUER="https://app.${LOCAL_BASE_DOMAIN}/dex"
NS="${SYSTEM_NAMESPACE}"
USERS=(alice bob carol)

# secret_value <secret> <key> – a value of a Secret in the system namespace, or nothing.
secret_value() {
  k -n "${NS}" get secret "$1" -o "jsonpath={.data.$2}" 2>/dev/null | base64 -d 2>/dev/null || true
}
random_password() { openssl rand -base64 18 | tr '+/' '-_'; }
bcrypt() { printf '%s' "$1" | (cd "${ROOT_DIR}" && go run ./hack/bcrypt); }

k create namespace "${NS}" --dry-run=client -o yaml | k apply -f - >/dev/null

log "Client secret and test users"
client_secret="$(secret_value dex-client client-secret)"
[[ -n "${client_secret}" ]] || client_secret="$(secret_value ide-workspaces-oidc client-secret)"
[[ -n "${client_secret}" ]] || client_secret="$(random_password)"
# dex-client is Dex's own copy; ide-workspaces-oidc is for the Helm values, and deploy.sh switches
# them to Dex as soon as it exists.
client_secrets=(dex-client)
[[ -n "${provider_only}" ]] || client_secrets+=(ide-workspaces-oidc)
for name in "${client_secrets[@]}"; do
  k -n "${NS}" create secret generic "${name}" --from-literal=client-secret="${client_secret}" \
    --dry-run=client -o yaml | k apply -f - >/dev/null
done

declare -A passwords hashes
user_args=()
for u in "${USERS[@]}"; do
  passwords[$u]="$(secret_value dex-test-users "$u")"
  [[ -n "${passwords[$u]}" ]] || passwords[$u]="$(random_password)"
  hashes[$u]="$(bcrypt "${passwords[$u]}")"
  user_args+=("--from-literal=$u=${passwords[$u]}")
done
k -n "${NS}" create secret generic dex-test-users "${user_args[@]}" --dry-run=client -o yaml | k apply -f - >/dev/null

log "Local CA for the web UI"
ca_file="$(dirname "${KIND_KUBECONFIG}")/kind-${KIND_CLUSTER}-ca.crt"
k -n cert-manager get secret ide-workspaces-local-ca -o jsonpath='{.data.ca\.crt}' | base64 -d >"${ca_file}"
k -n "${NS}" create secret generic local-ca --from-file=ca.crt="${ca_file}" \
  --dry-run=client -o yaml | k apply -f - >/dev/null

log "Installing Dex ${DEX_VERSION}"
# Verified against config.yaml.dist of Dex v2.46.1 (versions.yaml): staticClients with secretEnv,
# staticPasswords with emailVerified and groups, oauth2.pkce.
config="$(cat <<YAML
issuer: ${ISSUER}
storage:
  type: memory
web:
  http: 0.0.0.0:5556
oauth2:
  skipApprovalScreen: true
  pkce:
    enforce: true
    codeChallengeMethodsSupported: ["S256"]
staticClients:
  - id: ide-workspaces
    secretEnv: DEX_CLIENT_SECRET
    name: ide-workspaces
    redirectURIs:
      - https://app.${LOCAL_BASE_DOMAIN}/auth/oidc/callback
enablePasswordDB: true
staticPasswords:
  - email: alice@example.org
    hash: "${hashes[alice]}"
    username: alice
    name: Alice Example
    userID: alice
    groups: [developers]
  - email: bob@example.org
    hash: "${hashes[bob]}"
    username: bob
    name: Bob Example
    userID: bob
  - email: carol@example.org
    hash: "${hashes[carol]}"
    username: carol
    name: Carol Unverified
    userID: carol
    emailVerified: false
YAML
)"
k -n "${NS}" create secret generic dex-config --from-literal=config.yaml="${config}" \
  --dry-run=client -o yaml | k apply -f - >/dev/null
checksum="$(printf '%s' "${config}${client_secret}" | sha256sum | cut -c1-16)"

k apply -f - >/dev/null <<YAML
apiVersion: apps/v1
kind: Deployment
metadata:
  name: dex
  namespace: ${NS}
  labels: { app.kubernetes.io/name: dex }
spec:
  replicas: 1
  selector:
    matchLabels: { app.kubernetes.io/name: dex }
  template:
    metadata:
      labels: { app.kubernetes.io/name: dex }
      annotations: { checksum/config: "${checksum}" }
    spec:
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        runAsUser: 1001
        runAsGroup: 1001
        seccompProfile: { type: RuntimeDefault }
      containers:
        - name: dex
          image: ghcr.io/dexidp/dex:${DEX_VERSION}
          command: ["dex", "serve", "/etc/dex/config/config.yaml"]
          env:
            - name: DEX_CLIENT_SECRET
              valueFrom:
                secretKeyRef: { name: dex-client, key: client-secret }
          ports:
            - { name: http, containerPort: 5556 }
          readinessProbe:
            httpGet: { path: /dex/healthz, port: http }
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities: { drop: ["ALL"] }
          resources:
            requests: { cpu: 10m, memory: 32Mi }
            limits: { memory: 128Mi }
          volumeMounts:
            - { name: config, mountPath: /etc/dex/config, readOnly: true }
      volumes:
        - name: config
          secret: { secretName: dex-config }
---
apiVersion: v1
kind: Service
metadata:
  name: dex
  namespace: ${NS}
  labels: { app.kubernetes.io/name: dex }
spec:
  selector: { app.kubernetes.io/name: dex }
  ports:
    - { name: http, port: 5556, targetPort: http }
---
# /dex on the app host; the more specific path wins over the web UI's route.
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: dex
  namespace: ${NS}
  labels: { app.kubernetes.io/name: dex }
spec:
  parentRefs:
    - { name: ide-workspaces, sectionName: app }
  hostnames: ["app.${LOCAL_BASE_DOMAIN}"]
  rules:
    - matches:
        - path: { type: PathPrefix, value: /dex }
      backendRefs:
        - { name: dex, port: 5556 }
YAML
k -n "${NS}" rollout status deployment/dex --timeout 2m >/dev/null

if [[ -n "${provider_only}" ]]; then
  log "Done. Set it up on the Settings page:"
  cat <<INFO
    Issuer:         ${ISSUER}
    Client ID:      ide-workspaces
    Client secret:  Secret ${NS}/dex-client, key client-secret
    CA certificate: ${ca_file}
    Test users:     alice@example.org, bob@example.org, carol@example.org (unverified),
                    passwords in the Secret ${NS}/dex-test-users
INFO
  exit 0
fi

if h -n "${NS}" status ide-workspaces >/dev/null 2>&1; then
  log "Switching the web UI to OIDC sign-in"
  h upgrade ide-workspaces "${ROOT_DIR}/charts/ide-workspaces" --namespace "${NS}" --reuse-values \
    -f "${ROOT_DIR}/hack/kind/dex-values.yaml" --set webui.oidc.issuer="${ISSUER}" --wait --timeout 3m >/dev/null
else
  log "The chart is not installed yet; make kind-deploy enables OIDC sign-in"
fi

log "Done."
cat <<INFO
    Issuer:      ${ISSUER}
    Test users (also in the Secret ${NS}/dex-test-users):
$(for u in "${USERS[@]}"; do printf '      %-6s %s\n' "$u" "${passwords[$u]}"; done)
INFO
