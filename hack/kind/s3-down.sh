#!/usr/bin/env bash
# Removes what `make s3-up` created (hack/kind/s3.sh): the container, the volume with all backups in
# it, the Secret, the certificate and the local state. The chart keeps the address in
# backups.allowedCIDRs until the next make kind-deploy.
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require docker kubectl

log "Removing the local S3 server and its data"
docker rm -f ide-s3 >/dev/null 2>&1 || true
docker volume rm ide-s3-data >/dev/null 2>&1 || true
if k get nodes >/dev/null 2>&1; then
  k -n "${SYSTEM_NAMESPACE}" delete certificate s3-tls --ignore-not-found >/dev/null
  k -n "${SYSTEM_NAMESPACE}" delete secret s3-test s3-tls --ignore-not-found >/dev/null
fi
rm -rf "${ROOT_DIR}/.kube/s3"
log "Done."
