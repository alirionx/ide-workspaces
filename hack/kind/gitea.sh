#!/usr/bin/env bash
# Starts a local Gitea with Actions and a runner next to the kind cluster (`make gitea-up`,
# FP11-F-11), like `make dex-up` does for OIDC. Idempotent; `make gitea-down` removes it again.
#
# Everything reaches Gitea at the same URL, https://gitea.127.0.0.1.nip.io:3443:
#   - the browser through nip.io (127.0.0.1) and the published port;
#   - the kind node (image pulls), the pods (web UI) and the runner through the Docker network
#     kind, where the container carries the host name as an alias;
#   - the jobs, which run in the runner's own Docker daemon, through --add-host.
# The certificate comes from the cluster's local CA (cert-manager), which the kind node, the
# runner, its jobs and the web UI (imageManagement.caSecret) trust.
#
# Test data: the private organisation acme with the empty repository images, an admin user and
# three tokens of it, kept in the Secret gitea-test of the system namespace:
#   repo-token      write:repository  link the repository in the web UI
#   registry-token  write:package     the workflow pushes images with it
#   pull-token      read:package      pull credentials of the repository
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require docker kubectl helm curl jq openssl

GITEA_VERSION="$(version images.gitea)"
RUNNER_VERSION="$(version images.gitea-runner)"
GITEA_HOST="${GITEA_HOST:-gitea.127.0.0.1.nip.io}"
GITEA_PORT="${GITEA_PORT:-3443}"
GITEA_URL="https://${GITEA_HOST}:${GITEA_PORT}"
GITEA_CONTAINER=ide-gitea
RUNNER_CONTAINER=ide-gitea-runner
ADMIN=gitea-admin
ORG=acme
REPO=images
NS="${SYSTEM_NAMESPACE}"
STATE="${ROOT_DIR}/.kube/gitea"
JOB_IMAGE="docker.gitea.com/runner-images:ubuntu-latest"

k get nodes >/dev/null 2>&1 || die "the kind cluster ${KIND_CLUSTER} is not running; run make kind-up first"
mkdir -p "${STATE}/tls" "${STATE}/runner"
chmod 700 "${STATE}"

# secret_value <secret> <key> – a value of a Secret in the system namespace, or nothing.
secret_value() {
  k -n "${NS}" get secret "$1" -o "jsonpath={.data.$2}" 2>/dev/null | base64 -d 2>/dev/null || true
}
random_password() { openssl rand -base64 18 | tr '+/' '-_'; }

k create namespace "${NS}" --dry-run=client -o yaml | k apply -f - >/dev/null

log "Certificate for ${GITEA_HOST}"
k apply -f - >/dev/null <<YAML
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: gitea-tls
  namespace: ${NS}
spec:
  secretName: gitea-tls
  dnsNames: ["${GITEA_HOST}"]
  issuerRef:
    group: cert-manager.io
    kind: ClusterIssuer
    name: ide-workspaces-local-ca
YAML
k -n "${NS}" wait certificate/gitea-tls --for=condition=Ready --timeout 2m >/dev/null
for key in tls.crt tls.key ca.crt; do
  k -n "${NS}" get secret gitea-tls -o "jsonpath={.data.${key/./\\.}}" | base64 -d >"${STATE}/tls/${key}"
done
chmod 600 "${STATE}/tls/tls.key"
ca="${STATE}/tls/ca.crt"
# The system CAs plus the local CA, for the runner and its jobs.
cat /etc/ssl/certs/ca-certificates.crt "${ca}" >"${STATE}/ca-bundle.crt"
k -n "${NS}" create secret generic local-ca --from-file=ca.crt="${ca}" \
  --dry-run=client -o yaml | k apply -f - >/dev/null

log "Gitea ${GITEA_VERSION}"
if [[ -z "$(docker ps -q -f "name=^${GITEA_CONTAINER}$")" ]]; then
  docker rm -f "${GITEA_CONTAINER}" >/dev/null 2>&1 || true
  # The rootless image runs as UID 1000; the key must be readable for it.
  [[ "$(id -u)" == 1000 ]] || chmod 644 "${STATE}/tls/tls.key"
  docker run -d --name "${GITEA_CONTAINER}" --restart unless-stopped \
    --network kind --network-alias "${GITEA_HOST}" -p "127.0.0.1:${GITEA_PORT}:${GITEA_PORT}" \
    -v ide-gitea-data:/var/lib/gitea -v ide-gitea-config:/etc/gitea -v "${STATE}/tls:/certs:ro" \
    -e GITEA__server__PROTOCOL=https -e GITEA__server__HTTP_PORT="${GITEA_PORT}" \
    -e GITEA__server__DOMAIN="${GITEA_HOST}" -e GITEA__server__ROOT_URL="${GITEA_URL}/" \
    -e GITEA__server__CERT_FILE=/certs/tls.crt -e GITEA__server__KEY_FILE=/certs/tls.key \
    -e GITEA__server__DISABLE_SSH=true -e GITEA__server__START_SSH_SERVER=false \
    -e GITEA__database__DB_TYPE=sqlite3 -e GITEA__security__INSTALL_LOCK=true \
    -e GITEA__service__DISABLE_REGISTRATION=true -e GITEA__actions__ENABLED=true \
    -e GITEA__packages__ENABLED=true -e GITEA__log__LEVEL=Warn \
    "gitea/gitea:${GITEA_VERSION}-rootless" >/dev/null
fi
for _ in $(seq 60); do
  curl -fsS --cacert "${ca}" "${GITEA_URL}/api/healthz" >/dev/null 2>&1 && break
  sleep 2
done
curl -fsS --cacert "${ca}" "${GITEA_URL}/api/healthz" >/dev/null || die "Gitea did not become healthy; see docker logs ${GITEA_CONTAINER}"
gitea_ip="$(docker inspect -f '{{(index .NetworkSettings.Networks "kind").IPAddress}}' "${GITEA_CONTAINER}")"

log "Admin user ${ADMIN}"
password="$(secret_value gitea-test admin-password)"
[[ -n "${password}" ]] || password="$(random_password)"
gitea_cli() { docker exec "${GITEA_CONTAINER}" gitea "$@"; }
if gitea_cli admin user list --admin 2>/dev/null | awk '{print $2}' | grep -qx "${ADMIN}"; then
  gitea_cli admin user change-password --username "${ADMIN}" --password "${password}" \
    --must-change-password=false >/dev/null
else
  gitea_cli admin user create --admin --username "${ADMIN}" --password "${password}" \
    --email "${ADMIN}@example.org" --must-change-password=false >/dev/null
fi

# api <method> <path> [json] – the Gitea API as the admin; prints the body, fails on errors.
api() {
  curl -fsS --cacert "${ca}" -u "${ADMIN}:${password}" -X "$1" -H 'Content-Type: application/json' \
    ${3:+--data "$3"} "${GITEA_URL}/api/v1$2"
}
# status <token> <path> – the HTTP status of a GET with a token.
status() {
  curl -s -o /dev/null -w '%{http_code}' --cacert "${ca}" -H "Authorization: token $1" "${GITEA_URL}/api/v1$2"
}

log "Organisation ${ORG} and repository ${ORG}/${REPO}"
api GET "/orgs/${ORG}" >/dev/null 2>&1 ||
  api POST /orgs "{\"username\":\"${ORG}\",\"visibility\":\"private\"}" >/dev/null
if ! api GET "/repos/${ORG}/${REPO}" >/dev/null 2>&1; then
  api POST "/orgs/${ORG}/repos" "{\"name\":\"${REPO}\",\"private\":true,\"default_branch\":\"main\"}" >/dev/null
fi
api PATCH "/repos/${ORG}/${REPO}" '{"has_actions":true}' >/dev/null

log "Tokens"
# token <key> <name> <scope> <check path> – keeps a working token, otherwise creates it anew.
declare -A tokens
token() {
  local value
  value="$(secret_value gitea-test "$1")"
  if [[ -z "${value}" || "$(status "${value}" "$4")" != 200 ]]; then
    api DELETE "/users/${ADMIN}/tokens/$2" >/dev/null 2>&1 || true
    value="$(api POST "/users/${ADMIN}/tokens" "{\"name\":\"$2\",\"scopes\":[\"$3\"]}" | jq -r .sha1)"
  fi
  tokens[$1]="${value}"
}
token repo-token ide-repo write:repository "/repos/${ORG}/${REPO}"
token registry-token ide-registry-push write:package "/packages/${ORG}"
token pull-token ide-pull read:package "/packages/${ORG}"
k -n "${NS}" create secret generic gitea-test --from-literal=admin-password="${password}" \
  --from-literal=repo-token="${tokens[repo-token]}" --from-literal=registry-token="${tokens[registry-token]}" \
  --from-literal=pull-token="${tokens[pull-token]}" --dry-run=client -o yaml | k apply -f - >/dev/null

log "Runner ${RUNNER_VERSION}"
runner_config="$(cat "${STATE}/runner/config.yaml" 2>/dev/null || true)"
cat >"${STATE}/runner/config.yaml" <<YAML
log:
  level: info
runner:
  file: /data/.runner
  capacity: 1
  labels: ["ubuntu-latest:docker://${JOB_IMAGE}"]
container:
  # Jobs run in the runner's Docker daemon, outside the network kind.
  options: --add-host=${GITEA_HOST}:${gitea_ip}
  # The system CAs plus the local CA for git, curl and Go in the jobs.
  volumes:
    - /etc/ide-ca/ca-bundle.crt:/etc/ssl/certs/ca-certificates.crt:ro
YAML
if [[ -z "$(docker ps -q -f "name=^${RUNNER_CONTAINER}$")" ]]; then
  docker rm -f "${RUNNER_CONTAINER}" >/dev/null 2>&1 || true
  gitea_cli actions generate-runner-token >"${STATE}/runner/token"
  chmod 600 "${STATE}/runner/token"
  # --privileged for the Docker daemon in the container (dind), on the developer machine only.
  docker run -d --name "${RUNNER_CONTAINER}" --restart unless-stopped --privileged --network kind \
    -v ide-gitea-runner-data:/data -v "${STATE}/runner:/runner:ro" \
    -v "${STATE}/ca-bundle.crt:/etc/ssl/certs/ca-certificates.crt:ro" \
    -v "${STATE}/ca-bundle.crt:/etc/ide-ca/ca-bundle.crt:ro" \
    --mount "type=bind,source=${ca},target=/etc/docker/certs.d/${GITEA_HOST}:${GITEA_PORT}/ca.crt,readonly" \
    -e CONFIG_FILE=/runner/config.yaml -e GITEA_INSTANCE_URL="${GITEA_URL}" \
    -e GITEA_RUNNER_NAME=ide-kind -e GITEA_RUNNER_LABELS="ubuntu-latest:docker://${JOB_IMAGE}" \
    -e GITEA_RUNNER_REGISTRATION_TOKEN_FILE=/runner/token \
    "gitea/runner:${RUNNER_VERSION}-dind" >/dev/null
elif [[ "${runner_config}" != "$(cat "${STATE}/runner/config.yaml")" ]]; then
  # Gitea has another address after a restart of the containers; the runner reads it at its start.
  docker restart "${RUNNER_CONTAINER}" >/dev/null
fi
for _ in $(seq 60); do
  docker logs "${RUNNER_CONTAINER}" 2>&1 | grep -qiE "declare successfully|runner: ide-kind" && break
  sleep 2
done

log "kind node trusts the local CA (image pulls from ${GITEA_HOST}:${GITEA_PORT})"
node="${KIND_CLUSTER}-control-plane"
target=/usr/local/share/ca-certificates/ide-workspaces-local-ca.crt
if ! docker exec "${node}" cmp -s "${target}" - <"${ca}" 2>/dev/null; then
  docker cp "${ca}" "${node}:${target}"
  docker exec "${node}" update-ca-certificates >/dev/null 2>&1
  # containerd reads the system CAs once; running containers keep running.
  docker exec "${node}" systemctl restart containerd
fi

if h -n "${NS}" status ide-workspaces >/dev/null 2>&1; then
  log "The web UI trusts the local CA for image repositories"
  h upgrade ide-workspaces "${ROOT_DIR}/charts/ide-workspaces" --namespace "${NS}" --reuse-values \
    --set imageManagement.caSecret.name=local-ca --wait --timeout 3m >/dev/null
else
  log "The chart is not installed yet; make kind-deploy sets imageManagement.caSecret then"
fi

log "Done."
cat <<INFO
    Gitea:       ${GITEA_URL} (admin ${ADMIN}, password: Secret ${NS}/gitea-test, key admin-password)
    Repository:  ${GITEA_URL}/${ORG}/${REPO} (private, empty)
    Registry:    ${GITEA_HOST}:${GITEA_PORT}/${ORG}
    Tokens:      Secret ${NS}/gitea-test, keys repo-token, registry-token, pull-token
                 (registry user and pull user: ${ADMIN})
INFO
