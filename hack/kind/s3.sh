#!/usr/bin/env bash
# Starts a local S3 server next to the kind cluster (`make s3-up`, FP14-F-14), like `make gitea-up`
# does for Git. Idempotent, and it renews the address after a restart; `make s3-down` removes it.
#
# versitygw serves the folder of a Docker volume at https://s3.127.0.0.1.nip.io:3900. The backup
# Jobs reach it through the Docker network kind, where the container carries the host name as an
# alias; the host reaches it through nip.io and the published port. The certificate comes from the
# cluster's local CA, which the Jobs trust through backups.caSecret, and backups.allowedCIDRs opens
# this one address for them. Endpoint, bucket and keys are in the Secret s3-test of the system
# namespace.
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require docker kubectl helm curl openssl

S3_VERSION="$(version backups.versitygw)"
S3_HOST="${S3_HOST:-s3.127.0.0.1.nip.io}"
S3_PORT="${S3_PORT:-3900}"
S3_URL="https://${S3_HOST}:${S3_PORT}"
S3_CONTAINER=ide-s3
S3_VOLUME=ide-s3-data
BUCKET=backups
NS="${SYSTEM_NAMESPACE}"
STATE="${ROOT_DIR}/.kube/s3"

k get nodes >/dev/null 2>&1 || die "the kind cluster ${KIND_CLUSTER} is not running; run make kind-up first"
mkdir -p "${STATE}/tls"
chmod 700 "${STATE}"

secret_value() {
  k -n "${NS}" get secret s3-test -o "jsonpath={.data.$1}" 2>/dev/null | base64 -d 2>/dev/null || true
}

k create namespace "${NS}" --dry-run=client -o yaml | k apply -f - >/dev/null

log "Certificate for ${S3_HOST}"
k apply -f - >/dev/null <<YAML
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: s3-tls
  namespace: ${NS}
spec:
  secretName: s3-tls
  dnsNames: ["${S3_HOST}"]
  issuerRef:
    group: cert-manager.io
    kind: ClusterIssuer
    name: ide-workspaces-local-ca
YAML
k -n "${NS}" wait certificate/s3-tls --for=condition=Ready --timeout 2m >/dev/null
for key in tls.crt tls.key ca.crt; do
  k -n "${NS}" get secret s3-tls -o "jsonpath={.data.${key/./\\.}}" | base64 -d >"${STATE}/tls/${key}"
done
chmod 600 "${STATE}/tls/tls.key"
ca="${STATE}/tls/ca.crt"
k -n "${NS}" create secret generic local-ca --from-file=ca.crt="${ca}" \
  --dry-run=client -o yaml | k apply -f - >/dev/null

access_key="$(secret_value access-key)"
secret_key="$(secret_value secret-key)"
[[ -n "${access_key}" ]] || access_key="IDE$(openssl rand -hex 8)"
[[ -n "${secret_key}" ]] || secret_key="$(openssl rand -hex 20)"

log "versitygw ${S3_VERSION}"
docker rm -f "${S3_CONTAINER}" >/dev/null 2>&1 || true
# The keys go through the environment of docker, not through its command line.
ROOT_ACCESS_KEY="${access_key}" ROOT_SECRET_KEY="${secret_key}" \
  docker run -d --name "${S3_CONTAINER}" --restart unless-stopped \
  --network kind --network-alias "${S3_HOST}" -p "127.0.0.1:${S3_PORT}:${S3_PORT}" \
  -v "${S3_VOLUME}:/data" -v "${STATE}/tls:/certs:ro" -e ROOT_ACCESS_KEY -e ROOT_SECRET_KEY \
  --entrypoint sh "versity/versitygw:${S3_VERSION}" -c \
  "mkdir -p /data/${BUCKET} && exec versitygw --port :${S3_PORT} --cert /certs/tls.crt --key /certs/tls.key posix /data" \
  >/dev/null
answers() {
  # Any HTTP answer will do: without keys the server refuses the request.
  curl -s -o /dev/null --max-time 5 --cacert "${ca}" "${S3_URL}/"
}
for _ in $(seq 30); do
  answers && break
  sleep 1
done
answers || die "the S3 server does not answer; see docker logs ${S3_CONTAINER}"
address="$(docker inspect -f '{{(index .NetworkSettings.Networks "kind").IPAddress}}' "${S3_CONTAINER}")"

k -n "${NS}" create secret generic s3-test --from-literal=endpoint="${S3_URL}" --from-literal=bucket="${BUCKET}" \
  --from-literal=access-key="${access_key}" --from-literal=secret-key="${secret_key}" \
  --from-literal=address="${address}" --dry-run=client -o yaml | k apply -f - >/dev/null

# Only a release that knows backups: its images must accept the settings.
if h -n "${NS}" get values ide-workspaces --all -o json 2>/dev/null | grep -q '"backups"'; then
  log "Backup Jobs may reach ${address} and trust the local CA"
  h upgrade ide-workspaces "${ROOT_DIR}/charts/ide-workspaces" --namespace "${NS}" --reset-then-reuse-values \
    --set backups.caSecret.name=local-ca --set "backups.allowedCIDRs=$(backup_cidrs "${address}")" --wait --timeout 3m >/dev/null
else
  log "Next: make kind-deploy opens the address for backup Jobs"
fi

log "Done."
cat <<INFO
    Endpoint:  ${S3_URL}
    Bucket:    ${BUCKET}
    Keys:      Secret ${NS}/s3-test, keys access-key and secret-key
INFO
