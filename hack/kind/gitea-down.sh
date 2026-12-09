#!/usr/bin/env bash
# Removes what `make gitea-up` created (hack/kind/gitea.sh): the Gitea and runner containers, their
# volumes, the test Secret and certificate, and the local state. The local CA stays trusted in the
# kind node; the web UI keeps imageManagement.caSecret until the next make kind-deploy.
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"
require docker kubectl

log "Removing Gitea and its runner"
docker rm -f ide-gitea-runner ide-gitea >/dev/null 2>&1 || true
docker volume rm ide-gitea-runner-data ide-gitea-data ide-gitea-config >/dev/null 2>&1 || true
if k get nodes >/dev/null 2>&1; then
  k -n "${SYSTEM_NAMESPACE}" delete secret gitea-test gitea-tls --ignore-not-found >/dev/null
  k -n "${SYSTEM_NAMESPACE}" delete certificate gitea-tls --ignore-not-found >/dev/null
fi
rm -rf "${ROOT_DIR}/.kube/gitea"
log "Done."
